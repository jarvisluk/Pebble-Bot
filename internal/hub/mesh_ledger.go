package hub

import (
	"bot-hub/internal/eventlog"
	"bot-hub/internal/state"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"
)

const (
	meshLedgerTasksStreamID         = "mesh:ledger:tasks"
	meshLedgerTaskUpsertedKind      = "ledger.task.upserted"
	meshLedgerRipplesStreamID       = "mesh:ledger:ripples"
	meshLedgerRippleUpsertedKind    = "ledger.ripple.upserted"
	meshLedgerRipplePostsStreamID   = "mesh:ledger:ripple_posts"
	meshLedgerRipplePostAppendedKind = "ledger.ripple_post.appended"
	meshLedgerWakeupsStreamID       = "mesh:ledger:wakeups"
	meshLedgerWakeupUpsertedKind    = "ledger.wakeup.upserted"
	meshLedgerWatchStatesStreamID      = "mesh:ledger:watch_states"
	meshLedgerWatchStateUpsertedKind   = "ledger.watch_state.upserted"
	meshLedgerVaultProposalsStreamID   = "mesh:ledger:vault_proposals"
	meshLedgerVaultProposalUpsertedKind = "ledger.vault_proposal.upserted"

	meshWakeupClaimStreamPrefix = "mesh:wakeup_claim:"
	meshWakeupClaimedKind       = "ledger.wakeup.claimed"
)

type meshLedgerTaskEvent struct {
	OriginHost string        `json:"originHost,omitempty"`
	UpdatedAt  string        `json:"updatedAt,omitempty"`
	Task       state.BotTask `json:"task"`
}

type meshLedgerRippleEvent struct {
	OriginHost string       `json:"originHost,omitempty"`
	UpdatedAt  string       `json:"updatedAt,omitempty"`
	Ripple     state.Ripple `json:"ripple"`
}

type meshLedgerRipplePostEvent struct {
	OriginHost string           `json:"originHost,omitempty"`
	UpdatedAt  string           `json:"updatedAt,omitempty"`
	Post       state.RipplePost `json:"post"`
}

type meshLedgerWakeupEvent struct {
	OriginHost string               `json:"originHost,omitempty"`
	UpdatedAt  string               `json:"updatedAt,omitempty"`
	Wakeup     state.DeferredWakeup `json:"wakeup"`
}

type meshLedgerWatchStateEvent struct {
	OriginHost string                  `json:"originHost,omitempty"`
	UpdatedAt  string                  `json:"updatedAt,omitempty"`
	WatchState state.RoutineWatchState `json:"watchState"`
}

type meshLedgerVaultProposalEvent struct {
	OriginHost string                        `json:"originHost,omitempty"`
	UpdatedAt  string                        `json:"updatedAt,omitempty"`
	Proposal   state.SyncedVaultSaveProposal `json:"proposal"`
}

type meshWakeupClaimEvent struct {
	OriginHost string `json:"originHost,omitempty"`
	WakeupID   string `json:"wakeupId,omitempty"`
	ClaimedAt  string `json:"claimedAt,omitempty"`
}

func isMeshLedgerStreamID(streamID string) bool {
	switch streamID {
	case meshLedgerTasksStreamID,
		meshLedgerRipplesStreamID,
		meshLedgerRipplePostsStreamID,
		meshLedgerWakeupsStreamID,
		meshLedgerWatchStatesStreamID,
		meshLedgerVaultProposalsStreamID:
		return true
	default:
		return false
	}
}

func hasMeshLedgerEvents(stats eventlog.ReconcileStats) bool {
	if stats.Received <= 0 {
		return false
	}
	if len(stats.ReceivedEvents) == 0 {
		return true
	}
	for i := range stats.ReceivedEvents {
		if isMeshLedgerStreamID(stats.ReceivedEvents[i].StreamID) {
			return true
		}
	}
	return false
}

func sanitizeTaskForLedgerSync(t state.BotTask, selfHost string) state.BotTask {
	cp := t
	// Never propagate host-local runtime session handles or ephemeral live text buffers.
	cp.RuntimeSessionID = ""
	cp.LiveText = ""
	cp.QueuedItems = nil
	cp.Queued = 0
	cp.QueueHeld = false
	cp.PendingSummary = false
	cp.StallAlert = nil
	cp.Placement = nil
	if strings.TrimSpace(cp.OriginHost) == "" {
		cp.OriginHost = strings.TrimSpace(selfHost)
	}
	if strings.TrimSpace(cp.UpdatedAt) == "" {
		cp.UpdatedAt = time.Now().UTC().Format(state.FixedWidthUTCFormat)
	}
	return cp
}

func sanitizeRippleForLedgerSync(r state.Ripple, selfHost string) state.Ripple {
	cp := r
	cp.Members = nil
	cp.LatestPost = nil
	if strings.TrimSpace(cp.OriginHost) == "" {
		cp.OriginHost = strings.TrimSpace(selfHost)
	}
	if strings.TrimSpace(cp.UpdatedAt) == "" {
		cp.UpdatedAt = time.Now().UTC().Format(state.FixedWidthUTCFormat)
	}
	return cp
}

func (h *Hub) publishMeshLedgerTask(t state.BotTask) {
	if h == nil || strings.TrimSpace(t.ID) == "" || strings.TrimSpace(t.BotID) == "" {
		return
	}
	evLog := h.EventLog()
	if evLog == nil {
		return
	}
	selfHost := h.selfCanonicalScheduleID()
	sanitized := sanitizeTaskForLedgerSync(t, selfHost)
	raw, err := json.Marshal(meshLedgerTaskEvent{
		OriginHost: selfHost,
		UpdatedAt:  sanitized.UpdatedAt,
		Task:       sanitized,
	})
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := evLog.AppendLocal(ctx, meshLedgerTasksStreamID, meshLedgerTaskUpsertedKind, raw); err == nil {
		h.notifyLocalSyncChange("eventlog", "")
	}
}

func (h *Hub) publishMeshLedgerRipple(r state.Ripple) {
	if h == nil || strings.TrimSpace(r.ID) == "" || strings.TrimSpace(r.BotID) == "" {
		return
	}
	evLog := h.EventLog()
	if evLog == nil {
		return
	}
	selfHost := h.selfCanonicalScheduleID()
	sanitized := sanitizeRippleForLedgerSync(r, selfHost)
	raw, err := json.Marshal(meshLedgerRippleEvent{
		OriginHost: selfHost,
		UpdatedAt:  sanitized.UpdatedAt,
		Ripple:     sanitized,
	})
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := evLog.AppendLocal(ctx, meshLedgerRipplesStreamID, meshLedgerRippleUpsertedKind, raw); err == nil {
		h.notifyLocalSyncChange("eventlog", "")
	}
}

func (h *Hub) publishMeshLedgerRipplePost(p state.RipplePost) {
	if h == nil || strings.TrimSpace(p.RippleID) == "" {
		return
	}
	evLog := h.EventLog()
	if evLog == nil {
		return
	}
	selfHost := h.selfCanonicalScheduleID()
	cp := p
	if strings.TrimSpace(cp.OriginHost) == "" {
		cp.OriginHost = selfHost
	}
	if strings.TrimSpace(cp.PostUID) == "" {
		cp.PostUID = fmt.Sprintf("rpost:%s:%s:%d", cp.OriginHost, cp.RippleID, cp.Seq)
	}
	nowStr := time.Now().UTC().Format(state.FixedWidthUTCFormat)
	raw, err := json.Marshal(meshLedgerRipplePostEvent{
		OriginHost: selfHost,
		UpdatedAt:  cmp.Or(strings.TrimSpace(cp.CreatedAt), nowStr),
		Post:       cp,
	})
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := evLog.AppendLocal(ctx, meshLedgerRipplePostsStreamID, meshLedgerRipplePostAppendedKind, raw); err == nil {
		h.notifyLocalSyncChange("eventlog", "")
	}
}

func (h *Hub) publishMeshLedgerWatchState(ws state.RoutineWatchState) {
	if h == nil || strings.TrimSpace(ws.BotID) == "" || strings.TrimSpace(ws.RoutineID) == "" {
		return
	}
	evLog := h.EventLog()
	if evLog == nil {
		return
	}
	selfHost := h.selfCanonicalScheduleID()
	raw, err := json.Marshal(meshLedgerWatchStateEvent{
		OriginHost: selfHost,
		UpdatedAt:  cmp.Or(strings.TrimSpace(ws.LastCheckedAt), time.Now().UTC().Format(state.FixedWidthUTCFormat)),
		WatchState: ws,
	})
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := evLog.AppendLocal(ctx, meshLedgerWatchStatesStreamID, meshLedgerWatchStateUpsertedKind, raw); err == nil {
		h.notifyLocalSyncChange("eventlog", "")
	}
}

func (h *Hub) publishMeshLedgerVaultProposal(p state.SyncedVaultSaveProposal) {
	if h == nil || strings.TrimSpace(p.ProposalID) == "" {
		return
	}
	evLog := h.EventLog()
	if evLog == nil {
		return
	}
	selfHost := h.selfCanonicalScheduleID()
	cp := p
	if strings.TrimSpace(cp.OriginHost) == "" {
		cp.OriginHost = selfHost
	}
	if strings.TrimSpace(cp.UpdatedAt) == "" {
		cp.UpdatedAt = time.Now().UTC().Format(state.FixedWidthUTCFormat)
	}
	raw, err := json.Marshal(meshLedgerVaultProposalEvent{
		OriginHost: selfHost,
		UpdatedAt:  cp.UpdatedAt,
		Proposal:   cp,
	})
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := evLog.AppendLocal(ctx, meshLedgerVaultProposalsStreamID, meshLedgerVaultProposalUpsertedKind, raw); err == nil {
		h.notifyLocalSyncChange("eventlog", "")
	}
}

func (h *Hub) publishMeshLedgerWakeup(w state.DeferredWakeup) {
	if h == nil || strings.TrimSpace(w.ID) == "" || strings.TrimSpace(w.TargetKind) == "" || strings.TrimSpace(w.TargetID) == "" {
		return
	}
	evLog := h.EventLog()
	if evLog == nil {
		return
	}
	selfHost := h.selfCanonicalScheduleID()
	cp := w
	if strings.TrimSpace(cp.OriginHost) == "" {
		cp.OriginHost = selfHost
	}
	if strings.TrimSpace(cp.UpdatedAt) == "" {
		cp.UpdatedAt = time.Now().UTC().Format(state.FixedWidthUTCFormat)
	}
	raw, err := json.Marshal(meshLedgerWakeupEvent{
		OriginHost: selfHost,
		UpdatedAt:  cp.UpdatedAt,
		Wakeup:     cp,
	})
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := evLog.AppendLocal(ctx, meshLedgerWakeupsStreamID, meshLedgerWakeupUpsertedKind, raw); err == nil {
		h.notifyLocalSyncChange("eventlog", "")
	}
}

// claimMeshWakeupFire records an idempotent cross-node claim in the EventLog
// before firing a wakeup so surviving online hosts do not double-fire a synced
// wakeup when multiple peers observe the origin host offline.
func (h *Hub) claimMeshWakeupFire(ctx context.Context, wakeupID string) bool {
	if h == nil {
		return true
	}
	id := strings.TrimSpace(wakeupID)
	if id == "" {
		return true
	}
	evLog := h.EventLog()
	if evLog == nil {
		return true
	}
	if ctx == nil {
		ctx = context.Background()
	}
	qCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()

	h.meshWakeupClaimMu.Lock()
	defer h.meshWakeupClaimMu.Unlock()

	streamID := meshWakeupClaimStreamPrefix + id
	selfHost := h.selfCanonicalScheduleID()
	if events, err := evLog.QueryStream(qCtx, streamID, eventlog.HLC{}, 0); err == nil {
		for _, ev := range events {
			if ev.Kind != "" && ev.Kind != meshWakeupClaimedKind {
				continue
			}
			var rec meshWakeupClaimEvent
			if json.Unmarshal(ev.Payload, &rec) == nil {
				if strings.TrimSpace(rec.OriginHost) != "" && !strings.EqualFold(strings.TrimSpace(rec.OriginHost), selfHost) {
					return false
				}
				return false
			}
		}
	}
	raw, err := json.Marshal(meshWakeupClaimEvent{
		OriginHost: selfHost,
		WakeupID:   id,
		ClaimedAt:  h.now().UTC().Format(state.FixedWidthUTCFormat),
	})
	if err != nil {
		return true
	}
	if _, err := evLog.AppendLocal(qCtx, streamID, meshWakeupClaimedKind, raw); err == nil {
		h.notifyLocalSyncChange("eventlog", "")
	}
	return true
}

func (h *Hub) publishLedgerFromLocalEvent(evt Event) {
	if h == nil || h.EventLog() == nil {
		return
	}
	switch evt.Type {
	case "task_created", "task_updated", "task_completed":
		switch p := evt.Payload.(type) {
		case state.BotTask:
			h.publishMeshLedgerTask(p)
		case *state.BotTask:
			if p != nil {
				h.publishMeshLedgerTask(*p)
			}
		}
	case "ripple_created", "ripple_updated":
		switch p := evt.Payload.(type) {
		case state.Ripple:
			h.publishMeshLedgerRipple(p)
		case *state.Ripple:
			if p != nil {
				h.publishMeshLedgerRipple(*p)
			}
		}
	case "ripple_post":
		switch p := evt.Payload.(type) {
		case state.RipplePost:
			h.publishMeshLedgerRipplePost(p)
		case *state.RipplePost:
			if p != nil {
				h.publishMeshLedgerRipplePost(*p)
			}
		}
	}
}

func (h *Hub) SyncMeshLedger(ctx context.Context) {
	h.SyncMeshLedgerFromStats(ctx, eventlog.ReconcileStats{})
}

func (h *Hub) SyncMeshLedgerFromStats(ctx context.Context, stats eventlog.ReconcileStats) {
	if h == nil || h.store == nil {
		return
	}
	evLog := h.EventLog()
	if evLog == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}

	h.meshLedgerSyncMu.Lock()
	if h.meshLedgerSyncLog != nil && h.meshLedgerSyncLog != evLog {
		h.meshLedgerSyncCursor = eventlog.HLC{}
		h.meshLedgerSyncInit = false
	}
	h.meshLedgerSyncLog = evLog
	warm := h.meshLedgerSyncInit || !h.meshLedgerSyncCursor.IsZero()
	var events []eventlog.Event
	if warm && len(stats.ReceivedEvents) > 0 && !stats.Partial {
		for i := range stats.ReceivedEvents {
			if isMeshLedgerStreamID(stats.ReceivedEvents[i].StreamID) {
				events = append(events, stats.ReceivedEvents[i])
			}
		}
		if len(events) > 1 {
			events = state.SortEventsByHLC(events)
		}
	} else {
		qCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		queryCursor := meshStreamQueryCursor(h.meshLedgerSyncCursor, warm, stats)
		for _, streamID := range []string{
			meshLedgerRipplesStreamID,
			meshLedgerRipplePostsStreamID,
			meshLedgerTasksStreamID,
			meshLedgerWakeupsStreamID,
			meshLedgerWatchStatesStreamID,
			meshLedgerVaultProposalsStreamID,
		} {
			evs, err := evLog.QueryStream(qCtx, streamID, queryCursor, 0)
			if err == nil && len(evs) > 0 {
				events = append(events, evs...)
			}
		}
		cancel()
		if len(events) > 1 {
			events = state.SortEventsByHLC(events)
		}
		h.meshLedgerSyncInit = true
	}
	if len(events) == 0 {
		h.meshLedgerSyncMu.Unlock()
		return
	}
	maxHLC := h.meshLedgerSyncCursor
	for _, ev := range events {
		if ev.HLC.Compare(maxHLC) > 0 {
			maxHLC = ev.HLC
		}
	}
	if !maxHLC.IsZero() && maxHLC.Compare(h.meshLedgerSyncCursor) > 0 {
		h.meshLedgerSyncCursor = maxHLC
	}
	h.meshLedgerSyncMu.Unlock()

	selfHost := h.selfCanonicalScheduleID()
	touchedRipples := make(map[string]struct{})
	touchedWakeupTargets := make(map[string][2]string)
	touchedWatchBots := make(map[string]struct{})
	var settledTasks []state.BotTask
	var notifiedWaiterIDs []string
	var pendingWakeups []state.DeferredWakeup
	var stoppedWakeupIDs []string

	for _, ev := range events {
		switch ev.Kind {
		case meshLedgerRippleUpsertedKind:
			var rec meshLedgerRippleEvent
			if json.Unmarshal(ev.Payload, &rec) != nil {
				continue
			}
			if !warm && strings.EqualFold(strings.TrimSpace(rec.OriginHost), selfHost) && strings.TrimSpace(rec.Ripple.ID) != "" {
				// Allow cold replay to recover if local DB was recreated; otherwise skip own echo.
			} else if warm && strings.EqualFold(strings.TrimSpace(rec.OriginHost), selfHost) {
				continue
			}
			r := rec.Ripple
			if strings.TrimSpace(r.OriginHost) == "" {
				r.OriginHost = strings.TrimSpace(rec.OriginHost)
			}
			if changed, err := h.store.UpsertSyncedRipple(r); err == nil && changed {
				touchedRipples[r.ID] = struct{}{}
			}

		case meshLedgerRipplePostAppendedKind:
			var rec meshLedgerRipplePostEvent
			if json.Unmarshal(ev.Payload, &rec) != nil {
				continue
			}
			if warm && strings.EqualFold(strings.TrimSpace(rec.OriginHost), selfHost) {
				continue
			}
			p := rec.Post
			if strings.TrimSpace(p.OriginHost) == "" {
				p.OriginHost = strings.TrimSpace(rec.OriginHost)
			}
			if inserted, err := h.store.UpsertSyncedRipplePost(p); err == nil && inserted {
				touchedRipples[p.RippleID] = struct{}{}
				h.BroadcastLocalSSE("ripple_post", p.BotID, p)
			}

		case meshLedgerTaskUpsertedKind:
			var rec meshLedgerTaskEvent
			if json.Unmarshal(ev.Payload, &rec) != nil {
				continue
			}
			if warm && strings.EqualFold(strings.TrimSpace(rec.OriginHost), selfHost) {
				continue
			}
			tk := rec.Task
			if strings.TrimSpace(tk.OriginHost) == "" {
				tk.OriginHost = strings.TrimSpace(rec.OriginHost)
			}
			// Never overwrite an actively running local task with a stale remote snapshot,
			// but still merge any newer synced stall/grace metadata (e.g. from a peer
			// forwarding or cross-host switch) so an active grace window is never lost.
			if run := h.lookupTaskRun(tk.ID); run != nil && !state.IsTaskTerminalStatus(tk.Status) {
				if tk.StallMeta != nil {
					if mergedMeta := run.mergeSyncedStallMeta(tk.StallMeta, h.now().UTC()); mergedMeta != nil {
						_ = h.store.UpdateBotTaskStallMeta(tk.ID, mergedMeta)
					}
				}
				continue
			}
			prev, hadPrev, _ := h.store.GetBotTask(tk.ID)
			changed, err := h.store.UpsertSyncedBotTask(tk)
			if err != nil {
				log.Printf("[mesh-ledger] upsert task=%s failed: %v", tk.ID, err)
				continue
			}
			if changed {
				if fresh, ok, gErr := h.store.GetBotTask(tk.ID); gErr == nil && ok {
					tk = fresh
				}
				h.reconcileSyncedTaskStallCards(prev, hadPrev, tk)
				h.InvalidateTaskPlacementCache(tk.ID)
				h.InvalidateBotStatusCache(tk.BotID)
				evtType := "task_updated"
				if state.IsTaskTerminalStatus(tk.Status) {
					evtType = "task_completed"
					settledTasks = append(settledTasks, tk)
					notifiedWaiterIDs = append(notifiedWaiterIDs, tk.ID)
				} else if tk.Status == state.TaskStatusPausedOffline {
					notifiedWaiterIDs = append(notifiedWaiterIDs, tk.ID)
				}
				h.BroadcastLocalSSE(evtType, tk.BotID, tk)
				if tk.RippleID != "" {
					touchedRipples[tk.RippleID] = struct{}{}
				}
			}

		case meshLedgerWakeupUpsertedKind:
			var rec meshLedgerWakeupEvent
			if json.Unmarshal(ev.Payload, &rec) != nil {
				continue
			}
			if warm && strings.EqualFold(strings.TrimSpace(rec.OriginHost), selfHost) {
				continue
			}
			w := rec.Wakeup
			if strings.TrimSpace(w.OriginHost) == "" {
				w.OriginHost = strings.TrimSpace(rec.OriginHost)
			}
			changed, err := h.store.UpsertSyncedDeferredWakeup(w)
			if err != nil {
				log.Printf("[mesh-ledger] upsert wakeup=%s failed: %v", w.ID, err)
				continue
			}
			if changed {
				if fresh, ok, gErr := h.store.GetDeferredWakeup(w.ID); gErr == nil && ok {
					w = fresh
				}
				if w.Status == state.WakeupStatusPending {
					pendingWakeups = append(pendingWakeups, w)
				} else {
					stoppedWakeupIDs = append(stoppedWakeupIDs, w.ID)
				}
				touchedWakeupTargets[w.TargetKind+":"+w.TargetID] = [2]string{w.TargetKind, w.TargetID}
			}
		case meshLedgerWatchStateUpsertedKind:
			var rec meshLedgerWatchStateEvent
			if json.Unmarshal(ev.Payload, &rec) != nil {
				continue
			}
			if warm && strings.EqualFold(strings.TrimSpace(rec.OriginHost), selfHost) {
				continue
			}
			if n, err := h.store.ImportRoutineWatchStates([]state.RoutineWatchState{rec.WatchState}); err == nil && n > 0 {
				if bid := strings.TrimSpace(rec.WatchState.BotID); bid != "" {
					touchedWatchBots[bid] = struct{}{}
				}
			}
		case meshLedgerVaultProposalUpsertedKind:
			var rec meshLedgerVaultProposalEvent
			if json.Unmarshal(ev.Payload, &rec) != nil {
				continue
			}
			if warm && strings.EqualFold(strings.TrimSpace(rec.OriginHost), selfHost) {
				continue
			}
			prop := rec.Proposal
			if strings.TrimSpace(prop.OriginHost) == "" {
				prop.OriginHost = strings.TrimSpace(rec.OriginHost)
			}
			if _, err := h.store.UpsertSyncedVaultSaveProposal(prop); err == nil {
				if state.IsVaultProposalTerminalStatus(prop.Status) {
					if localEntry, ok := h.takeVaultSaveProposal(prop.ProposalID); ok {
						wipePendingVaultSaveEntry(localEntry)
					}
				}
			}
		}
	}

	for bid := range touchedWatchBots {
		h.InvalidateBotStatusCache(bid)
		h.BroadcastLocalSSE("routine_updated", bid, map[string]any{"botId": bid, "synced": true})
		if st, err := h.statusOne(bid); err == nil {
			h.BroadcastLocalSSE("bot_status", bid, st)
		}
	}

	for rid := range touchedRipples {
		if r, ok, err := h.store.GetRipple(rid); err == nil && ok {
			hydrated := h.hydrateRipple(r, true)
			h.BroadcastLocalSSE("ripple_updated", hydrated.BotID, hydrated)
		}
	}
	for _, tid := range notifiedWaiterIDs {
		h.notifyTaskWaiters(tid)
	}
	for _, tk := range settledTasks {
		h.onTaskSettled(tk)
	}
	stoppedWakeupSet := make(map[string]struct{}, len(stoppedWakeupIDs))
	for _, wid := range stoppedWakeupIDs {
		stoppedWakeupSet[wid] = struct{}{}
		h.stopWakeupTimer(wid)
	}
	for _, w := range pendingWakeups {
		if _, stopped := stoppedWakeupSet[w.ID]; stopped {
			continue
		}
		if cur, ok, gErr := h.store.GetDeferredWakeup(w.ID); gErr == nil && ok && cur.Status != state.WakeupStatusPending {
			h.stopWakeupTimer(w.ID)
			continue
		}
		h.armWakeupTimer(w)
	}
	for _, pair := range touchedWakeupTargets {
		h.broadcastWakeupsUpdatedLocal(pair[0], pair[1])
	}
}
