package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/eventlog"
	"bot-hub/internal/state"
	"context"
	"encoding/json"
	"strings"
	"time"
)

const (
	meshBotTrashStreamID    = "mesh:bot_trash"
	meshBotTrashTrashedKind = "mesh.bot_trash.trashed"
	meshBotTrashClearedKind = "mesh.bot_trash.cleared"
)

type meshBotTrashEvent struct {
	ID           string `json:"id"`
	Action       string `json:"action,omitempty"`
	BotJSON      string `json:"botJson,omitempty"`
	Instructions string `json:"instructions,omitempty"`
	DeletedAt    string `json:"deletedAt,omitempty"`
	ExpiresAt    string `json:"expiresAt,omitempty"`
	DeletedBy    string `json:"deletedBy,omitempty"`
	UpdatedAt    string `json:"updatedAt"`
}

func sanitizeBotForMeshTrash(b config.BotConfig) config.BotConfig {
	cp := cloneBotsSlice([]config.BotConfig{b})[0]
	cp.Workspace = ""
	cp.Schedules = config.SanitizePortableSchedules(cp.Schedules)
	if len(cp.Env) > 0 {
		filtered := make(map[string]string, len(cp.Env))
		for k, v := range cp.Env {
			if config.ContainsEnvRef(v) {
				filtered[k] = v
			}
		}
		if len(filtered) > 0 {
			cp.Env = filtered
		} else {
			cp.Env = nil
		}
	}
	return cp
}

func (h *Hub) recordMeshBotTrashedToEventLog(rec state.TrashedBotRecord, rawBot config.BotConfig) {
	if h == nil {
		return
	}
	evLog := h.EventLog()
	if evLog == nil {
		return
	}
	id := strings.TrimSpace(rec.ID)
	if id == "" {
		return
	}
	sanitized := sanitizeBotForMeshTrash(rawBot)
	botBytes, err := json.Marshal(sanitized)
	if err != nil {
		return
	}
	updatedAt := strings.TrimSpace(rec.DeletedAt)
	if updatedAt == "" {
		updatedAt = time.Now().UTC().Format(state.FixedWidthUTCFormat)
	}
	payload, err := json.Marshal(meshBotTrashEvent{
		ID:           id,
		Action:       "trashed",
		BotJSON:      string(botBytes),
		Instructions: rec.Instructions,
		DeletedAt:    rec.DeletedAt,
		ExpiresAt:    rec.ExpiresAt,
		DeletedBy:    strings.TrimSpace(rec.DeletedBy),
		UpdatedAt:    updatedAt,
	})
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := evLog.AppendLocal(ctx, meshBotTrashStreamID, meshBotTrashTrashedKind, payload); err == nil {
		h.notifyLocalSyncChange("eventlog", "")
	}
}

func (h *Hub) recordMeshBotTrashClearedToEventLog(botID, action string) {
	if h == nil {
		return
	}
	evLog := h.EventLog()
	if evLog == nil {
		return
	}
	id := strings.TrimSpace(botID)
	if id == "" {
		return
	}
	payload, err := json.Marshal(meshBotTrashEvent{
		ID:        id,
		Action:    strings.TrimSpace(action),
		UpdatedAt: time.Now().UTC().Format(state.FixedWidthUTCFormat),
	})
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := evLog.AppendLocal(ctx, meshBotTrashStreamID, meshBotTrashClearedKind, payload); err == nil {
		h.notifyLocalSyncChange("eventlog", "")
	}
}

func (h *Hub) invalidateMeshBotTrashCache() {
	if h == nil {
		return
	}
	h.meshBotTrashSyncMu.Lock()
	h.meshBotTrashSyncCursor = eventlog.HLC{}
	h.meshBotTrashSyncLog = nil
	h.meshBotTrashSyncEvGen = 0
	h.meshBotTrashSyncRemoteGen = 0
	h.meshBotTrashSyncHasEvGen = false
	h.meshBotTrashSyncMu.Unlock()
}

func (h *Hub) SyncMeshBotTrash(ctx context.Context) {
	h.SyncMeshBotTrashFromStats(ctx, eventlog.ReconcileStats{})
}

func (h *Hub) SyncMeshBotTrashFromStats(ctx context.Context, stats eventlog.ReconcileStats) {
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
	evGen := evLog.LocalAppendGen()
	remoteGen := evLog.RemoteIngestGen()
	h.meshBotTrashSyncMu.Lock()
	defer h.meshBotTrashSyncMu.Unlock()
	if h.meshBotTrashSyncLog != nil && h.meshBotTrashSyncLog != evLog {
		h.meshBotTrashSyncCursor = eventlog.HLC{}
		h.meshBotTrashSyncEvGen = 0
		h.meshBotTrashSyncRemoteGen = 0
		h.meshBotTrashSyncHasEvGen = false
	}
	h.meshBotTrashSyncLog = evLog
	warm := h.meshBotTrashSyncHasEvGen || !h.meshBotTrashSyncCursor.IsZero()
	if stats.Received == 0 && h.meshBotTrashSyncHasEvGen && h.meshBotTrashSyncEvGen == evGen && h.meshBotTrashSyncRemoteGen == remoteGen {
		return
	}
	var events []eventlog.Event
	if warm && len(stats.ReceivedEvents) > 0 && !stats.Partial {
		events = extractStreamEventsSorted(stats.ReceivedEvents, meshBotTrashStreamID)
	} else {
		qCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		queryCursor := meshStreamQueryCursor(h.meshBotTrashSyncCursor, warm, stats)
		var err error
		events, err = evLog.QueryStream(qCtx, meshBotTrashStreamID, queryCursor, 0)
		if err != nil {
			return
		}
	}
	if len(events) == 0 {
		h.meshBotTrashSyncEvGen = evGen
		h.meshBotTrashSyncRemoteGen = remoteGen
		h.meshBotTrashSyncHasEvGen = true
		return
	}
	maxHLC := h.meshBotTrashSyncCursor
	type trashWinner struct {
		ev      eventlog.Event
		payload meshBotTrashEvent
		kind    string
	}
	winners := make(map[string]trashWinner)
	for _, ev := range events {
		if ev.HLC.Compare(maxHLC) > 0 {
			maxHLC = ev.HLC
		}
		var p meshBotTrashEvent
		if json.Unmarshal(ev.Payload, &p) != nil {
			continue
		}
		id := strings.TrimSpace(p.ID)
		if id == "" {
			continue
		}
		if p.UpdatedAt == "" {
			p.UpdatedAt = p.DeletedAt
		}
		cur, exists := winners[id]
		if !exists {
			winners[id] = trashWinner{ev: ev, payload: p, kind: ev.Kind}
			continue
		}
		newer, equal := isScheduleNewer(p.UpdatedAt, cur.payload.UpdatedAt)
		if newer || (equal && isEventTieBreakWinner(ev, cur.ev)) {
			winners[id] = trashWinner{ev: ev, payload: p, kind: ev.Kind}
		}
	}
	now := time.Now().UTC()
	skippedActive := false
	var minSkippedHLC eventlog.HLC
	for id, win := range winners {
		switch win.kind {
		case meshBotTrashTrashedKind:
			if exp, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(win.payload.ExpiresAt)); err == nil && !exp.After(now) {
				continue
			}
			h.lanesMu.RLock()
			_, active := h.lanes[id]
			h.lanesMu.RUnlock()
			if active {
				skippedActive = true
				if minSkippedHLC.IsZero() || win.ev.HLC.Compare(minSkippedHLC) < 0 {
					minSkippedHLC = win.ev.HLC
				}
				continue
			}
			if existing, ok, err := h.store.GetTrashedBot(id); err == nil && ok {
				newer, _ := isScheduleNewer(win.payload.DeletedAt, existing.DeletedAt)
				if !newer {
					continue
				}
			}
			rec := state.TrashedBotRecord{
				ID:           id,
				BotJSON:      win.payload.BotJSON,
				Instructions: win.payload.Instructions,
				DeletedAt:    win.payload.DeletedAt,
				ExpiresAt:    win.payload.ExpiresAt,
				DeletedBy:    win.payload.DeletedBy,
			}
			if err := h.store.PutTrashedBot(rec); err == nil {
				h.broadcast(Event{Type: "bot_trash_updated", BotID: id, Payload: BotTrashUpdatedPayload{ID: id, Action: "trashed"}})
			}
		case meshBotTrashClearedKind:
			existing, ok, err := h.store.GetTrashedBot(id)
			if err != nil || !ok {
				continue
			}
			newer, equal := isScheduleNewer(win.payload.UpdatedAt, existing.DeletedAt)
			if !newer && !equal {
				continue
			}
			action := strings.TrimSpace(win.payload.Action)
			if action == "" {
				action = "purged"
			}
			if action == "purged" || action == "expired" {
				if err := h.purgeTrashedRecord(existing); err == nil {
					h.broadcast(Event{Type: "bot_trash_updated", BotID: id, Payload: BotTrashUpdatedPayload{ID: id, Action: action}})
				}
			} else {
				if removed, err := h.store.DeleteTrashedBot(id); err == nil && removed {
					h.broadcast(Event{Type: "bot_trash_updated", BotID: id, Payload: BotTrashUpdatedPayload{ID: id, Action: action}})
				}
			}
		}
	}
	if !skippedActive {
		if !maxHLC.IsZero() && maxHLC.Compare(h.meshBotTrashSyncCursor) > 0 {
			h.meshBotTrashSyncCursor = maxHLC
		}
		h.meshBotTrashSyncEvGen = evGen
		h.meshBotTrashSyncRemoteGen = remoteGen
		h.meshBotTrashSyncHasEvGen = true
	} else {
		h.meshBotTrashSyncHasEvGen = false
		if !minSkippedHLC.IsZero() && !h.meshBotTrashSyncCursor.IsZero() && minSkippedHLC.Compare(h.meshBotTrashSyncCursor) <= 0 {
			h.meshBotTrashSyncCursor = predecessorHLC(minSkippedHLC)
		}
	}
}
