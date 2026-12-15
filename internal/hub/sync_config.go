package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/eventlog"
	"bot-hub/internal/project"
	"bot-hub/internal/state"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
)

var joinBotIDRe = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)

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
		cp.AllowedProjects = config.CloneAllowedProjects(b.AllowedProjects)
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

func stateMetaToConfigMeta(st state.PortableMetaState) map[string]config.PortableBotMeta {
	if len(st.Bots) == 0 {
		return nil
	}
	out := make(map[string]config.PortableBotMeta, len(st.Bots))
	for botID, bm := range st.Bots {
		cm := config.PortableBotMeta{
			UpdatedAt: bm.UpdatedAt,
			UpdatedBy: bm.UpdatedBy,
			Deleted:   bm.Deleted,
		}
		if len(bm.Schedules) > 0 {
			delAt := make(map[string]string)
			var delIDs []string
			for sid, sm := range bm.Schedules {
				if sm.Deleted {
					delIDs = append(delIDs, sid)
					if sm.DeletedAt != "" {
						delAt[sid] = sm.DeletedAt
					} else if sm.UpdatedAt != "" {
						delAt[sid] = sm.UpdatedAt
					}
				}
			}
			if len(delIDs) > 0 {
				sort.Strings(delIDs)
				cm.DeletedSchedules = delIDs
				cm.DeletedScheduleAt = delAt
			}
		}
		out[botID] = cm
	}
	return out
}

func stateProjectMetaToConfigMeta(st state.PortableMetaState) map[string]config.PortableProjectMeta {
	if len(st.Projects) == 0 {
		return nil
	}
	out := make(map[string]config.PortableProjectMeta, len(st.Projects))
	for pid, pm := range st.Projects {
		out[pid] = config.PortableProjectMeta{
			UpdatedAt: pm.UpdatedAt,
			UpdatedBy: pm.UpdatedBy,
			Deleted:   pm.Deleted,
		}
	}
	return out
}

func reconcilePortableMetaInStore(store *state.Store, bots []config.BotConfig, projects []project.ProjectConfig, hostID string, now time.Time) state.PortableMetaState {
	if store == nil {
		return state.PortableMetaState{}
	}
	if now.IsZero() {
		now = time.Now()
	}
	nowStr := now.UTC().Format(state.FixedWidthUTCFormat)
	hostID = strings.TrimSpace(hostID)

	st, err := store.UpdatePortableMeta(func(meta *state.PortableMetaState) error {
		activeBots := make(map[string]bool, len(bots))
		for _, b := range bots {
			id := strings.TrimSpace(b.ID)
			if id == "" {
				continue
			}
			activeBots[id] = true
			digest := config.PortableBotDigest(b)
			prev, existed := meta.Bots[id]
			if prev.Schedules == nil {
				prev.Schedules = make(map[string]state.PortableScheduleMeta)
			}

			activeScheds := make(map[string]bool, len(b.Schedules))
			schedChanged := false
			for _, sc := range b.Schedules {
				sid := sc.EffectiveID()
				if sid == "" {
					continue
				}
				activeScheds[sid] = true
				sDigest := config.PortableScheduleDigest(sc)
				prevS, sExisted := prev.Schedules[sid]
				if !sExisted || prevS.Deleted || prevS.Digest != sDigest {
					prev.Schedules[sid] = state.PortableScheduleMeta{
						UpdatedAt: nowStr,
						UpdatedBy: hostID,
						Deleted:   false,
						Digest:    sDigest,
					}
					if sExisted {
						schedChanged = true
					}
				}
			}
			for sid, prevS := range prev.Schedules {
				if !activeScheds[sid] && !prevS.Deleted {
					prevS.Deleted = true
					prevS.DeletedAt = nowStr
					prevS.UpdatedAt = nowStr
					prevS.UpdatedBy = hostID
					prevS.Digest = ""
					prev.Schedules[sid] = prevS
					schedChanged = true
				}
			}

			if !existed || prev.Deleted || prev.Digest != digest || schedChanged {
				prev.Deleted = false
				prev.DeletedAt = ""
				prev.Digest = digest
				prev.UpdatedAt = nowStr
				prev.UpdatedBy = hostID
			}
			meta.Bots[id] = prev
		}

		for id, prev := range meta.Bots {
			if !activeBots[id] && !prev.Deleted {
				prev.Deleted = true
				prev.DeletedAt = nowStr
				prev.UpdatedAt = nowStr
				prev.UpdatedBy = hostID
				prev.Digest = ""
				meta.Bots[id] = prev
			}
		}

		activeProjects := make(map[string]bool, len(projects))
		for _, p := range projects {
			pid := strings.TrimSpace(p.ID)
			if pid == "" {
				continue
			}
			activeProjects[pid] = true
			digest := config.PortableProjectDigest(p)
			prev, existed := meta.Projects[pid]
			if !existed || prev.Deleted || prev.Digest != digest {
				ts := state.NormalizeTimestampUTC(p.UpdatedAt)
				if ts == "" {
					ts = nowStr
				}
				prev.Deleted = false
				prev.DeletedAt = ""
				prev.Digest = digest
				prev.UpdatedAt = ts
				prev.UpdatedBy = hostID
			}
			meta.Projects[pid] = prev
		}
		for pid, prev := range meta.Projects {
			if !activeProjects[pid] && !prev.Deleted {
				prev.Deleted = true
				prev.DeletedAt = nowStr
				prev.UpdatedAt = nowStr
				prev.UpdatedBy = hostID
				prev.Digest = ""
				meta.Projects[pid] = prev
			}
		}
		return nil
	})
	if err != nil {
		return state.PortableMetaState{}
	}
	return st
}

func (h *Hub) SyncPortableMetaSnapshot() {
	if h == nil || h.store == nil {
		return
	}
	h.lanesMu.RLock()
	var (
		bots     []config.BotConfig
		projects []project.ProjectConfig
	)
	if h.cfg != nil {
		bots = cloneBotsSlice(h.cfg.Bots)
		projects = config.CloneProjects(h.cfg.Projects)
	}
	h.lanesMu.RUnlock()
	reconcilePortableMetaInStore(h.store, bots, projects, h.HostID(), time.Now())
	h.recordPortableEntitiesToEventLog(bots, projects)
}

func (h *Hub) RecordProjectDeletionTombstone(projectID string) {
	if h == nil || h.store == nil {
		return
	}
	hostID := h.HostID()
	_ = h.store.RecordProjectTombstone(projectID, hostID, time.Now())
	id := strings.TrimSpace(projectID)
	if id == "" {
		return
	}
	if evLog := h.EventLog(); evLog != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		cur, ok, err := evLog.GetEntity(ctx, eventlog.EntityTypeProject, id)
		if err == nil && ok && cur.Deleted {
			return
		}
		payload, perr := eventlog.EncodeEntityPayload(eventlog.EntityPayload{
			EntityID:   id,
			OriginHost: hostID,
			Deleted:    true,
		})
		if perr == nil {
			_, _ = evLog.AppendLocal(ctx, "project:"+id, "project.deleted", payload)
		}
	}
}

func (h *Hub) RecordBotDeletionTombstone(botID string) {
	if h == nil || h.store == nil {
		return
	}
	hostID := h.HostID()
	_ = h.store.RecordBotTombstone(botID, hostID, time.Now())
	id := strings.TrimSpace(botID)
	if id == "" {
		return
	}
	if evLog := h.EventLog(); evLog != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		cur, ok, err := evLog.GetEntity(ctx, eventlog.EntityTypeBot, id)
		if err == nil && ok && cur.Deleted {
			return
		}
		payload, perr := eventlog.EncodeEntityPayload(eventlog.EntityPayload{
			EntityID:   id,
			OriginHost: hostID,
			Deleted:    true,
		})
		if perr == nil {
			_, _ = evLog.AppendLocal(ctx, "bot:"+id, "bot.deleted", payload)
		}
	}
}

func (h *Hub) recordPortableEntitiesToEventLog(bots []config.BotConfig, projects []project.ProjectConfig) {
	if h == nil {
		return
	}
	evLog := h.EventLog()
	if evLog == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	hostID := h.HostID()

	for _, b := range bots {
		id := strings.TrimSpace(b.ID)
		if id == "" {
			continue
		}
		snap := config.PortableBotConfig{
			ID:               id,
			Name:             strings.TrimSpace(b.Name),
			Tag:              b.Tag,
			Description:      b.Description,
			Avatar:           b.Avatar,
			Color:            b.Color,
			PrivateSessions:  b.PrivateSessions,
			WorkspaceSandbox: b.WorkspaceSandbox,
			ProjectTarget:    b.ProjectTarget,
			AllowedProjects:  config.SanitizePortableAllowedProjects(b.AllowedProjects),
			Schedules:        config.SanitizePortableSchedules(b.Schedules),
		}
		data, err := json.Marshal(snap)
		if err != nil {
			continue
		}
		cur, ok, gerr := evLog.GetEntity(ctx, eventlog.EntityTypeBot, id)
		if gerr == nil && ok && !cur.Deleted && bytes.Equal(cur.Data, data) {
			continue
		}
		payload, perr := eventlog.EncodeEntityPayload(eventlog.EntityPayload{
			EntityID:   id,
			OriginHost: hostID,
			Data:       data,
		})
		if perr == nil {
			_, _ = evLog.AppendLocal(ctx, "bot:"+id, "bot.updated", payload)
		}
	}

	sanitizedProjects := config.ExportPortableWithOptions(&config.HubConfig{Projects: projects}, hostID, config.PortableExportOptions{}).Projects
	for _, proj := range sanitizedProjects {
		pid := strings.TrimSpace(proj.ID)
		if pid == "" {
			continue
		}
		data, err := json.Marshal(proj)
		if err != nil {
			continue
		}
		rootCommit := strings.ToLower(strings.TrimSpace(proj.RootCommit))
		cur, ok, gerr := evLog.GetEntity(ctx, eventlog.EntityTypeProject, pid)
		if gerr == nil && ok && !cur.Deleted && bytes.Equal(cur.Data, data) && strings.EqualFold(strings.TrimSpace(cur.RootCommit), rootCommit) {
			continue
		}
		payload, perr := eventlog.EncodeEntityPayload(eventlog.EntityPayload{
			EntityID:   pid,
			OriginHost: hostID,
			RootCommit: rootCommit,
			Data:       data,
		})
		if perr == nil {
			_, _ = evLog.AppendLocal(ctx, "project:"+pid, "project.updated", payload)
		}
	}
}

func (h *Hub) RecordScheduleDeletionTombstone(botID, routineID string) {
	if h == nil || h.store == nil {
		return
	}
	_ = h.store.RecordScheduleTombstone(botID, routineID, h.HostID(), time.Now())
}

func (h *Hub) ConfigSnapshotForJoin() *config.HubConfig {
	if h == nil {
		return nil
	}
	h.lanesMu.RLock()
	defer h.lanesMu.RUnlock()
	if h.cfg == nil {
		return nil
	}
	return &config.HubConfig{
		ProjectRoot:         h.cfg.ProjectRoot,
		SharedDir:           h.cfg.SharedDir,
		PrimaryBotID:        h.cfg.PrimaryBotID,
		PinnedBots:          append([]string(nil), h.cfg.PinnedBots...),
		PinnedBotsUpdatedAt: h.cfg.PinnedBotsUpdatedAt,
		DefaultHarness:      h.cfg.DefaultHarness,
		DefaultModel:        h.cfg.DefaultModel,
		Memory:              cloneMemoryConfig(h.cfg.Memory),
		Projects:            config.CloneProjects(h.cfg.Projects),
		Bots:                cloneBotsSlice(h.cfg.Bots),
		Sync:                cloneSyncConfig(h.cfg.Sync),
	}
}

func (h *Hub) ExportPortableBundle(sourceHost string) config.PortableBundle {
	if h == nil {
		return config.PortableBundle{}
	}
	h.lanesMu.RLock()
	if h.cfg == nil {
		h.lanesMu.RUnlock()
		return config.PortableBundle{}
	}
	var bgSnap *config.BackgroundModelConfig
	if h.cfg.BackgroundModel != nil {
		cp := *h.cfg.BackgroundModel
		bgSnap = &cp
	}
	cfgSnap := &config.HubConfig{
		PrimaryBotID:        h.cfg.PrimaryBotID,
		PinnedBots:          append([]string(nil), h.cfg.PinnedBots...),
		PinnedBotsUpdatedAt: h.cfg.PinnedBotsUpdatedAt,
		Memory:              cloneMemoryConfig(h.cfg.Memory),
		BackgroundModel:     bgSnap,
		Mesh:                config.CloneMeshConfig(h.cfg.Mesh),
		Projects:            config.CloneProjects(h.cfg.Projects),
		Bots:                cloneBotsSlice(h.cfg.Bots),
	}
	h.lanesMu.RUnlock()

	host := strings.TrimSpace(sourceHost)
	if host == "" {
		host = h.HostID()
	}
	var (
		botMeta             map[string]config.PortableBotMeta
		projectMeta         map[string]config.PortableProjectMeta
		primaryBotUpdatedAt string
	)
	if h.store != nil {
		st := reconcilePortableMetaInStore(h.store, cfgSnap.Bots, cfgSnap.Projects, host, time.Now())
		botMeta = stateMetaToConfigMeta(st)
		projectMeta = stateProjectMetaToConfigMeta(st)
		primaryBotUpdatedAt = strings.TrimSpace(st.PrimaryBotUpdatedAt)
	}
	return config.ExportPortableWithOptions(cfgSnap, host, config.PortableExportOptions{
		BotMeta:             botMeta,
		ProjectMeta:         projectMeta,
		PrimaryBotUpdatedAt: primaryBotUpdatedAt,
	})
}

func (h *Hub) ApplyPortableBundle(bundle config.PortableBundle) (changed bool, added []string, updated []string, cfgSnap *config.HubConfig, err error) {
	res, snap, err := h.ApplyPortableBundleWithOptions(bundle, config.PortableApplyOptions{})
	return res.Changed, res.Added, res.Updated, snap, err
}

func (h *Hub) ApplyPortableBundleWithOptions(bundle config.PortableBundle, opts config.PortableApplyOptions) (res config.PortableApplyResult, cfgSnap *config.HubConfig, err error) {
	if h == nil || h.cfg == nil {
		return res, nil, errors.New("hub unavailable")
	}

	selfHost := h.HostID()
	now := time.Now()
	nowStr := now.UTC().Format(state.FixedWidthUTCFormat)

	h.lanesMu.Lock()
	if h.isClosed() {
		h.lanesMu.Unlock()
		return res, nil, ErrHubClosed
	}

	if h.store != nil {
		localState := reconcilePortableMetaInStore(h.store, h.cfg.Bots, h.cfg.Projects, selfHost, now)
		localMeta := stateMetaToConfigMeta(localState)
		if opts.LocalBotMeta == nil {
			opts.LocalBotMeta = localMeta
		} else {
			mergedMeta := make(map[string]config.PortableBotMeta, len(localMeta)+len(opts.LocalBotMeta))
			for k, v := range localMeta {
				mergedMeta[k] = v
			}
			for k, v := range opts.LocalBotMeta {
				mergedMeta[k] = v
			}
			opts.LocalBotMeta = mergedMeta
		}
		localProjMeta := stateProjectMetaToConfigMeta(localState)
		if opts.LocalProjectMeta == nil {
			opts.LocalProjectMeta = localProjMeta
		} else {
			mergedProjMeta := make(map[string]config.PortableProjectMeta, len(localProjMeta)+len(opts.LocalProjectMeta))
			for k, v := range localProjMeta {
				mergedProjMeta[k] = v
			}
			for k, v := range opts.LocalProjectMeta {
				mergedProjMeta[k] = v
			}
			opts.LocalProjectMeta = mergedProjMeta
		}
		if opts.LocalPrimaryBotUpdatedAt == "" {
			opts.LocalPrimaryBotUpdatedAt = strings.TrimSpace(localState.PrimaryBotUpdatedAt)
		}
	}

	prevPrimary := h.cfg.PrimaryBotID
	prevPinned := append([]string(nil), h.cfg.PinnedBots...)
	prevPinnedAt := h.cfg.PinnedBotsUpdatedAt
	prevBots := cloneBotsSlice(h.cfg.Bots)
	prevMem := cloneMemoryConfig(h.cfg.Memory)
	prevMesh := config.CloneMeshConfig(h.cfg.Mesh)
	prevProjects := config.CloneProjects(h.cfg.Projects)

	res, err = config.ApplyPortableWithOptions(h.cfg, bundle, opts)
	if err != nil {
		h.cfg.PrimaryBotID = prevPrimary
		h.cfg.PinnedBots = prevPinned
		h.cfg.PinnedBotsUpdatedAt = prevPinnedAt
		h.cfg.Bots = prevBots
		h.cfg.Memory = prevMem
		h.cfg.Mesh = prevMesh
		h.cfg.Projects = prevProjects
		h.lanesMu.Unlock()
		return config.PortableApplyResult{}, nil, err
	}

	updatedSet := make(map[string]bool, len(res.Updated))
	for _, id := range res.Updated {
		updatedSet[id] = true
	}

	cfgByID := make(map[string]config.BotConfig, len(h.cfg.Bots))
	for _, b := range h.cfg.Bots {
		cfgByID[b.ID] = b
	}

	type removedLane struct {
		botID string
		lane  *botLane
	}
	var removed []removedLane
	for id, lane := range h.lanes {
		if _, exists := cfgByID[id]; !exists {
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
		cfgByID[b.ID] = b
		h.startLaneLocked(b)
		h.syncBotWorkspaceTokenLocked(&b)
		if lane := h.lanes[b.ID]; lane != nil {
			addedSnaps = append(addedSnaps, h.snapshotLaneLocked(lane))
		}
	}
	h.order = nextOrder

	pinnedChanged := !slices.Equal(prevPinned, h.cfg.PinnedBots) || prevPinnedAt != h.cfg.PinnedBotsUpdatedAt
	memChanged := !reflect.DeepEqual(prevMem, h.cfg.Memory)
	var nextMemEngineCfg *config.MemoryConfig
	if memChanged {
		nextMemEngineCfg = cloneMemoryConfig(h.cfg.Memory)
	}
	cfgSnap = &config.HubConfig{
		ProjectRoot: h.cfg.ProjectRoot,
		SharedDir:   h.cfg.SharedDir,
		Projects:     config.CloneProjects(h.cfg.Projects),
		Bots:         cloneBotsSlice(h.cfg.Bots),
		PrimaryBotID: h.cfg.PrimaryBotID,
	}
	h.lanesMu.Unlock()

	if h.store != nil {
		skippedSet := make(map[string]bool, len(res.SkippedBots))
		for _, id := range res.SkippedBots {
			skippedSet[id] = true
		}
		addedSet := make(map[string]bool, len(res.Added))
		for _, id := range res.Added {
			addedSet[id] = true
		}
		_, _ = h.store.UpdatePortableMeta(func(meta *state.PortableMetaState) error {
			if cfgSnap.PrimaryBotID != prevPrimary && cfgSnap.PrimaryBotID != "" {
				meta.PrimaryBotID = cfgSnap.PrimaryBotID
				ts := state.NormalizeTimestampUTC(bundle.PrimaryBotUpdatedAt)
				if ts == "" {
					ts = nowStr
				}
				meta.PrimaryBotUpdatedAt = ts
			}
			for _, pb := range bundle.Bots {
				id := strings.TrimSpace(pb.ID)
				if id == "" || skippedSet[id] {
					if opts.SkipBots[id] {
						if curBot, ok := cfgByID[id]; ok {
							bm := meta.Bots[id]
							bm.Deleted = false
							bm.DeletedAt = ""
							bm.Digest = config.PortableBotDigest(curBot)
							bm.UpdatedAt = nowStr
							bm.UpdatedBy = selfHost
							meta.Bots[id] = bm
						}
					}
					continue
				}
				ts := state.NormalizeTimestampUTC(pb.UpdatedAt)
				if ts == "" {
					ts = nowStr
				}
				by := strings.TrimSpace(pb.UpdatedBy)
				if by == "" {
					by = strings.TrimSpace(bundle.SourceHost)
				}
				if pb.Deleted {
					bm := meta.Bots[id]
					bm.Deleted = true
					bm.DeletedAt = ts
					bm.UpdatedAt = ts
					bm.UpdatedBy = by
					bm.Digest = ""
					meta.Bots[id] = bm
					continue
				}
				if !addedSet[id] && !updatedSet[id] {
					if len(pb.DeletedSchedules) > 0 {
						bm := meta.Bots[id]
						if bm.Schedules == nil {
							bm.Schedules = make(map[string]state.PortableScheduleMeta)
						}
						for _, sid := range pb.DeletedSchedules {
							sid = strings.TrimSpace(sid)
							if sid != "" {
								bm.Schedules[sid] = state.PortableScheduleMeta{
									UpdatedAt: ts,
									UpdatedBy: by,
									Deleted:   true,
									DeletedAt: ts,
								}
							}
						}
						meta.Bots[id] = bm
					}
					continue
				}
				if curBot, ok := cfgByID[id]; ok {
					bm := meta.Bots[id]
					if bm.Schedules == nil {
						bm.Schedules = make(map[string]state.PortableScheduleMeta)
					}
					for _, sid := range pb.DeletedSchedules {
						sid = strings.TrimSpace(sid)
						if sid != "" {
							bm.Schedules[sid] = state.PortableScheduleMeta{
								UpdatedAt: ts,
								UpdatedBy: by,
								Deleted:   true,
								DeletedAt: ts,
							}
						}
					}
					for _, sc := range curBot.Schedules {
						sid := sc.EffectiveID()
						if sid == "" {
							continue
						}
						bm.Schedules[sid] = state.PortableScheduleMeta{
							UpdatedAt: ts,
							UpdatedBy: by,
							Deleted:   false,
							Digest:    config.PortableScheduleDigest(sc),
						}
					}
					bm.Deleted = false
					bm.DeletedAt = ""
					bm.Digest = config.PortableBotDigest(curBot)
					if opts.MergeBots[id] {
						bm.UpdatedAt = nowStr
						bm.UpdatedBy = selfHost
					} else {
						bm.UpdatedAt = ts
						bm.UpdatedBy = by
					}
					meta.Bots[id] = bm
				}
			}

			projByID := make(map[string]project.ProjectConfig, len(cfgSnap.Projects))
			for _, p := range cfgSnap.Projects {
				projByID[strings.TrimSpace(p.ID)] = p
			}
			for _, rp := range bundle.Projects {
				pid := strings.TrimSpace(rp.ID)
				if pid == "" || opts.SkipProjects[pid] {
					continue
				}
				if curProj, ok := projByID[pid]; ok {
					ts := state.NormalizeTimestampUTC(curProj.UpdatedAt)
					if ts == "" {
						ts = nowStr
					}
					pm := meta.Projects[pid]
					pm.Deleted = false
					pm.DeletedAt = ""
					pm.Digest = config.PortableProjectDigest(curProj)
					pm.UpdatedAt = ts
					pm.UpdatedBy = strings.TrimSpace(bundle.SourceHost)
					if pm.UpdatedBy == "" {
						pm.UpdatedBy = selfHost
					}
					meta.Projects[pid] = pm
				}
			}
			for _, dp := range bundle.DeletedProjects {
				pid := strings.TrimSpace(dp.ID)
				if pid == "" || opts.SkipProjects[pid] {
					continue
				}
				if _, stillActive := projByID[pid]; stillActive {
					continue
				}
				ts := state.NormalizeTimestampUTC(dp.DeletedAt)
				if ts == "" {
					ts = nowStr
				}
				by := strings.TrimSpace(dp.UpdatedBy)
				if by == "" {
					by = strings.TrimSpace(bundle.SourceHost)
				}
				meta.Projects[pid] = state.PortableProjectMeta{
					UpdatedAt: ts,
					UpdatedBy: by,
					Deleted:   true,
					DeletedAt: ts,
				}
			}
			return nil
		})
	}

	for _, rem := range removed {
		rem.lane.beginStop(errTurnUserStopped)
		h.cancelIsolatedByBot(rem.botID)
		h.cancelTasksByBot(rem.botID)
		if h.desktop != nil {
			h.desktop.CancelTakeoversByBot(rem.botID)
		}
		h.CancelApprovalsByBot(rem.botID)
		h.CancelQuestionsByBot(rem.botID)
		h.CancelSecretsByBot(rem.botID)
		h.clearSessionAllow(rem.botID)
		h.RevokeBotToken(rem.botID)
		if h.localDeskPool != nil {
			h.localDeskPool.RemoveSlot(rem.botID)
		}
		rem.lane.waitStopped()
		h.InvalidateBotStatusCache(rem.botID)
		h.InvalidateBotCommandsCache(rem.botID)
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
		h.InvalidateBotCommandsCache(snap.bot.ID)
		st := h.buildBotStatus(snap)
		h.broadcast(Event{Type: "bot_created", BotID: st.ID, Payload: st})
	}
	for _, snap := range updatedSnaps {
		h.InvalidateBotStatusCache(snap.bot.ID)
		h.InvalidateBotCommandsCache(snap.bot.ID)
		st := h.buildBotStatus(snap)
		h.broadcast(Event{Type: "bot_status", BotID: st.ID, Payload: st})
	}
	if res.Changed {
		settingsChanged := false
		if memChanged {
			if h.memory != nil {
				h.memory.UpdateConfig(buildMemoryEngineConfigWithDreamLabel(nextMemEngineCfg, "", h.BackgroundModelEffectiveLabel()))
				h.maybeKickMeshBackgroundEmbed()
			}
			if nextMemEngineCfg != nil && nextMemEngineCfg.Embedding != nil && nextMemEngineCfg.Embedding.UpdatedAt != "" {
				h.recordMeshEmbeddingPolicyToEventLog(nextMemEngineCfg.Embedding)
			}
			settingsChanged = true
		}
		if pinnedChanged || h.cfg.PrimaryBotID != prevPrimary {
			settingsChanged = true
		}
		if settingsChanged {
			h.broadcast(Event{Type: "settings_changed"})
		}
		if bundle.MeshSchedule != nil && cfgSnap != nil {
			h.recordMeshScheduleToEventLog(h.MeshDeviceScheduleSnapshot())
		}
		h.notifySchedulesChanged()
	}
	return res, cfgSnap, nil
}

func (h *Hub) SyncAutoConfig() (enabled bool, intervalSec int) {
	if h == nil {
		return false, 0
	}
	h.lanesMu.RLock()
	defer h.lanesMu.RUnlock()
	if h.cfg == nil {
		return false, 0
	}
	if h.cfg.Sync == nil {
		return true, 0
	}
	return h.cfg.Sync.AutoSyncEnabled(), h.cfg.Sync.IntervalSec
}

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

func (h *Hub) UpsertClusterPeer(peer config.SyncPeerConfig) error {
	if h == nil || h.cfg == nil {
		return errors.New("hub unavailable")
	}
	peer.ID = strings.TrimSpace(peer.ID)
	peer.Label = strings.TrimSpace(peer.Label)
	peer.URL = strings.TrimRight(strings.TrimSpace(peer.URL), "/")
	peer.Token = strings.TrimSpace(peer.Token)
	if peer.URL == "" {
		return errors.New("peer url is required")
	}
	if peer.ID == "" {
		peer.ID = peer.Label
	}
	if peer.ID == "" {
		peer.ID = peer.URL
	}
	if peer.Label == "" {
		peer.Label = peer.ID
	}
	if peer.Priority <= 0 {
		peer.Priority = 20
	}

	apply := func(sc *config.SyncConfig) {
		replaced := false
		for i := range sc.Peers {
			curID := strings.TrimSpace(sc.Peers[i].ID)
			curURL := strings.TrimRight(strings.TrimSpace(sc.Peers[i].URL), "/")
			if (curID != "" && curID == peer.ID) || (curURL != "" && strings.EqualFold(curURL, peer.URL)) {
				if peer.Token == "" {
					peer.Token = sc.Peers[i].Token
				}
				sc.Peers[i] = peer
				replaced = true
				break
			}
		}
		if !replaced {
			sc.Peers = append(sc.Peers, peer)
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

func (h *Hub) RenameLocalBotForJoin(oldID, newID string) error {
	if h == nil || h.cfg == nil {
		return errors.New("hub unavailable")
	}
	oldID = strings.TrimSpace(oldID)
	newID = strings.TrimSpace(newID)
	if oldID == "" || newID == "" || oldID == newID {
		return errors.New("distinct oldId and newId are required")
	}
	if !joinBotIDRe.MatchString(newID) {
		return fmt.Errorf("invalid bot id %q", newID)
	}

	h.lanesMu.Lock()
	if h.isClosed() {
		h.lanesMu.Unlock()
		return ErrHubClosed
	}
	oldLane, exists := h.lanes[oldID]
	if !exists {
		h.lanesMu.Unlock()
		return fmt.Errorf("bot %q not found: %w", oldID, ErrBotNotFound)
	}
	if _, conflict := h.lanes[newID]; conflict {
		h.lanesMu.Unlock()
		return fmt.Errorf("bot %q already exists", newID)
	}

	oldBot := oldLane.bot
	oldWS := oldBot.Workspace
	newWS := filepath.Join(h.cfg.ProjectRoot, "workspaces", newID)
	if h.cfg.ProjectRoot == "" {
		newWS = "./workspaces/" + newID
	}

	renamed := oldBot
	renamed.ID = newID
	renamed.Workspace = newWS

	if h.cfg.ConfigPath != "" {
		err := config.UpdateRaw(h.cfg, func(raw *config.HubConfig) error {
			for i := range raw.Bots {
				if raw.Bots[i].ID == oldID {
					raw.Bots[i].ID = newID
					raw.Bots[i].Workspace = "./workspaces/" + newID
					return nil
				}
			}
			return fmt.Errorf("bot %q not found in config", oldID)
		})
		if err != nil {
			h.lanesMu.Unlock()
			return fmt.Errorf("save config: %w", err)
		}
	}

	if oldWS != "" && newWS != "" && oldWS != newWS {
		if _, err := os.Stat(oldWS); err == nil {
			if _, dstErr := os.Stat(newWS); os.IsNotExist(dstErr) {
				_ = os.MkdirAll(filepath.Dir(newWS), 0o755)
				_ = os.Rename(oldWS, newWS)
			}
		}
	}

	delete(h.lanes, oldID)
	oldLane.beginStop(errTurnUserStopped)

	for i := range h.cfg.Bots {
		if h.cfg.Bots[i].ID == oldID {
			config.NormalizeBot(&renamed, h.cfg)
			h.cfg.Bots[i] = renamed
			break
		}
	}
	for i := range h.order {
		if h.order[i] == oldID {
			h.order[i] = newID
			break
		}
	}
	h.startLaneLocked(renamed)
	h.syncBotWorkspaceTokenLocked(&renamed)
	newSnap := h.snapshotLaneLocked(h.lanes[newID])
	h.lanesMu.Unlock()

	h.RevokeBotToken(oldID)
	oldLane.waitStopped()

	if h.store != nil {
		_ = h.store.ReassignBotData(oldID, newID)
		nowStr := time.Now().UTC().Format(state.FixedWidthUTCFormat)
		hostID := h.HostID()
		_, _ = h.store.UpdatePortableMeta(func(meta *state.PortableMetaState) error {
			prev := meta.Bots[oldID]
			delete(meta.Bots, oldID)
			prev.Deleted = false
			prev.DeletedAt = ""
			prev.Digest = config.PortableBotDigest(renamed)
			prev.UpdatedAt = nowStr
			prev.UpdatedBy = hostID
			meta.Bots[newID] = prev
			return nil
		})
	}
	h.InvalidateBotStatusCache(oldID)
	h.InvalidateBotStatusCache(newID)
	h.InvalidateBotCommandsCache(oldID)
	h.InvalidateBotCommandsCache(newID)
	st := h.buildBotStatus(newSnap)
	h.broadcast(Event{Type: "bot_deleted", BotID: oldID, Payload: map[string]any{"id": oldID}})
	h.broadcast(Event{Type: "bot_created", BotID: newID, Payload: st})
	h.notifySchedulesChanged()
	return nil
}

func (h *Hub) RenameLocalProjectForJoin(oldID, newID string) error {
	if h == nil || h.cfg == nil {
		return errors.New("hub unavailable")
	}
	oldID = strings.TrimSpace(oldID)
	newID = strings.TrimSpace(newID)
	if oldID == "" || newID == "" || oldID == newID {
		return errors.New("distinct oldId and newId are required")
	}
	if err := project.ValidateProjectID(newID); err != nil {
		return err
	}
	nowStr := time.Now().UTC().Format(time.RFC3339)

	h.lanesMu.Lock()
	defer h.lanesMu.Unlock()
	if h.isClosed() {
		return ErrHubClosed
	}
	oldIdx := -1
	for i, p := range h.cfg.Projects {
		if p.ID == newID {
			return fmt.Errorf("project %q already exists", newID)
		}
		if p.ID == oldID {
			oldIdx = i
		}
	}
	if oldIdx < 0 {
		return fmt.Errorf("project %q not found", oldID)
	}
	prevProjects := config.CloneProjects(h.cfg.Projects)
	h.cfg.Projects[oldIdx].ID = newID
	h.cfg.Projects[oldIdx].UpdatedAt = nowStr
	renamed := config.CloneProjectConfig(h.cfg.Projects[oldIdx])

	if h.cfg.ConfigPath != "" {
		err := config.UpdateRaw(h.cfg, func(raw *config.HubConfig) error {
			for i := range raw.Projects {
				if raw.Projects[i].ID == oldID {
					raw.Projects[i].ID = newID
					raw.Projects[i].UpdatedAt = nowStr
					return nil
				}
			}
			return nil
		})
		if err != nil {
			h.cfg.Projects = prevProjects
			return fmt.Errorf("save config: %w", err)
		}
	}
	if h.store != nil {
		hostID := h.HostID()
		ts := time.Now().UTC().Format(state.FixedWidthUTCFormat)
		_, _ = h.store.UpdatePortableMeta(func(meta *state.PortableMetaState) error {
			prev := meta.Projects[oldID]
			delete(meta.Projects, oldID)
			prev.Deleted = false
			prev.DeletedAt = ""
			prev.Digest = config.PortableProjectDigest(renamed)
			prev.UpdatedAt = ts
			prev.UpdatedBy = hostID
			meta.Projects[newID] = prev
			return nil
		})
	}
	return nil
}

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
