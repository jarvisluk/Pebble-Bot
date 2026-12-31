package hub

import (
	"bot-hub/internal/eventlog"
	"bot-hub/internal/state"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
)

func predecessorHLC(h eventlog.HLC) eventlog.HLC {
	if h.IsZero() {
		return eventlog.HLC{}
	}
	if h.Logical > 0 {
		return eventlog.HLC{PhysicalMs: h.PhysicalMs, Logical: h.Logical - 1}
	}
	if h.PhysicalMs > 0 {
		return eventlog.HLC{PhysicalMs: h.PhysicalMs - 1, Logical: math.MaxUint32}
	}
	return eventlog.HLC{}
}

func meshStreamQueryCursor(cur eventlog.HLC, warm bool, stats eventlog.ReconcileStats) eventlog.HLC {
	if !warm || cur.IsZero() {
		return eventlog.HLC{}
	}
	if stats.Received <= 0 {
		return cur
	}
	if stats.MinReceivedHLC.IsZero() {
		return eventlog.HLC{}
	}
	pred := predecessorHLC(stats.MinReceivedHLC)
	if pred.IsZero() {
		return eventlog.HLC{}
	}
	if pred.Compare(cur) < 0 {
		return pred
	}
	return cur
}

func extractStreamEventsSorted(events []eventlog.Event, streamID string) []eventlog.Event {
	var out []eventlog.Event
	for i := range events {
		if events[i].StreamID == streamID {
			out = append(out, events[i])
		}
	}
	if len(out) > 1 {
		slices.SortFunc(out, func(a, b eventlog.Event) int {
			return a.HLC.Compare(b.HLC)
		})
	}
	return out
}

const (
	meshBotReadStateStreamID    = "mesh:bot_read_state"
	meshBotReadStateUpdatedKind = "bot.read_state.updated"
)

type meshBotReadStateEvent struct {
	OriginHost string             `json:"originHost,omitempty"`
	UpdatedAt  string             `json:"updatedAt,omitempty"`
	State      state.BotReadState `json:"state"`
}

// BotReadPayload is returned by PUT /api/bots/{id}/read and broadcast via the
// "bot_read" SSE event whenever a bot's read watermark or manual-unread flag changes.
type BotReadPayload struct {
	BotID            string `json:"botId"`
	LastReadAt       string `json:"lastReadAt,omitempty"`
	LastReadMsgID    string `json:"lastReadMsgId,omitempty"`
	FirstUnreadMsgID string `json:"firstUnreadMsgId,omitempty"`
	UnreadCount      int    `json:"unreadCount"`
	ManualUnread     bool   `json:"manualUnread,omitempty"`
}

func unreadSummaryToPayload(sum state.BotUnreadSummary) BotReadPayload {
	return BotReadPayload{
		BotID:            sum.BotID,
		LastReadAt:       sum.LastReadAt,
		LastReadMsgID:    sum.LastReadMsgID,
		FirstUnreadMsgID: sum.FirstUnreadMsgID,
		UnreadCount:      sum.UnreadCount,
		ManualUnread:     sum.ManualUnread,
	}
}

func hasMeshBotReadStateEvents(stats eventlog.ReconcileStats) bool {
	if stats.Received <= 0 {
		return false
	}
	if len(stats.ReceivedEvents) == 0 {
		return true
	}
	for i := range stats.ReceivedEvents {
		if stats.ReceivedEvents[i].StreamID == meshBotReadStateStreamID {
			return true
		}
	}
	return false
}

func (h *Hub) publishMeshBotReadState(st state.BotReadState) {
	if h == nil || strings.TrimSpace(st.BotID) == "" {
		return
	}
	evLog := h.EventLog()
	if evLog == nil {
		return
	}
	raw, err := json.Marshal(meshBotReadStateEvent{
		OriginHost: h.selfCanonicalScheduleID(),
		UpdatedAt:  time.Now().UTC().Format(state.FixedWidthUTCFormat),
		State:      st,
	})
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, _ = evLog.AppendLocal(ctx, meshBotReadStateStreamID, meshBotReadStateUpdatedKind, raw)
}

// BroadcastBotReadState computes and emits the latest authoritative bot_read SSE
// payload for botID to local subscribers.
func (h *Hub) BroadcastBotReadState(botID string) {
	if h == nil || h.store == nil {
		return
	}
	botID = strings.TrimSpace(botID)
	if botID == "" || !h.hasBot(botID) {
		return
	}
	if sum, err := h.store.GetBotUnreadSummary(botID); err == nil {
		h.BroadcastLocalSSE("bot_read", botID, unreadSummaryToPayload(sum))
	}
}

// MarkBotRead updates the bot's read cursor (or manual unread flag), persists it
// in SQLite, replicates via Mesh EventLog (and HTTP Syncer fallback), and
// broadcasts a local SSE bot_read event.
func (h *Hub) MarkBotRead(botID, lastReadMsgID, lastReadAt string, manualUnread bool) (BotReadPayload, error) {
	if h == nil {
		return BotReadPayload{}, ErrHubClosed
	}
	botID = strings.TrimSpace(botID)
	if !h.hasBot(botID) {
		return BotReadPayload{}, fmt.Errorf("%w: %s", ErrBotNotFound, botID)
	}
	if h.store == nil {
		return BotReadPayload{BotID: botID, ManualUnread: manualUnread}, nil
	}
	originHost := h.selfCanonicalScheduleID()
	var (
		st      state.BotReadState
		changed bool
		err     error
	)
	if manualUnread {
		st, changed, err = h.store.MarkBotManualUnread(botID, originHost)
	} else {
		st, changed, err = h.store.MarkBotRead(botID, lastReadMsgID, lastReadAt, originHost)
	}
	if err != nil {
		return BotReadPayload{}, err
	}
	sum, err := h.store.GetBotUnreadSummary(botID)
	if err != nil {
		return BotReadPayload{}, err
	}
	payload := unreadSummaryToPayload(sum)
	if changed {
		h.publishMeshBotReadState(st)
		h.notifyLocalSyncChange("read_state", botID)
		h.BroadcastLocalSSE("bot_read", botID, payload)
	}
	return payload, nil
}

// SyncMeshBotReadState replays replicated bot_read_state events from peers and
// applies monotonic max-merge / LWW rules locally, broadcasting local SSE bot_read
// events whenever a bot's effective state changes.
func (h *Hub) SyncMeshBotReadState(ctx context.Context) {
	h.SyncMeshBotReadStateFromStats(ctx, eventlog.ReconcileStats{})
}

// SyncMeshBotReadStateFromStats replays replicated bot_read_state events using
// stats.ReceivedEvents directly when available and complete (!stats.Partial),
// bypassing monotonic HLC cursor skips on late/out-of-order peer events. On
// cold start, partial syncs, or stats without ReceivedEvents, it falls back to
// QueryStream from min(curCursor, predecessorHLC(stats.MinReceivedHLC)).
func (h *Hub) SyncMeshBotReadStateFromStats(ctx context.Context, stats eventlog.ReconcileStats) {
	if h == nil || h.store == nil {
		return
	}
	evLog := h.EventLog()
	if evLog == nil {
		return
	}
	zzIf(ctx == nil, func() { ctx = context.Background() })
	h.meshBotReadSyncMu.Lock()
	defer h.meshBotReadSyncMu.Unlock()
	if h.meshBotReadSyncLog != nil && h.meshBotReadSyncLog != evLog {
		h.meshBotReadSyncCursor = eventlog.HLC{}
		h.meshBotReadSyncInit = false
	}
	h.meshBotReadSyncLog = evLog
	warm := h.meshBotReadSyncInit || !h.meshBotReadSyncCursor.IsZero()
	isColdReplay := !warm
	var events []eventlog.Event
	if warm && len(stats.ReceivedEvents) > 0 && !stats.Partial {
		events = extractStreamEventsSorted(stats.ReceivedEvents, meshBotReadStateStreamID)
	} else {
		qCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		queryCursor := meshStreamQueryCursor(h.meshBotReadSyncCursor, warm, stats)
		var err error
		events, err = evLog.QueryStream(qCtx, meshBotReadStateStreamID, queryCursor, 0)
		if err != nil {
			return
		}
		h.meshBotReadSyncInit = true
	}
	if len(events) == 0 {
		return
	}
	selfHost := h.selfCanonicalScheduleID()
	maxHLC := h.meshBotReadSyncCursor
	changedBots := make(map[string]struct{})
	for _, ev := range events {
		if ev.HLC.Compare(maxHLC) > 0 {
			maxHLC = ev.HLC
		}
		if ev.Kind != meshBotReadStateUpdatedKind {
			continue
		}
		var rec meshBotReadStateEvent
		if json.Unmarshal(ev.Payload, &rec) != nil {
			continue
		}
		if !isColdReplay && strings.EqualFold(strings.TrimSpace(rec.OriginHost), selfHost) {
			continue
		}
		st := rec.State
		if strings.TrimSpace(st.BotID) == "" {
			continue
		}
		if _, changed, err := h.store.MergeBotReadState(st); err == nil && changed {
			changedBots[strings.TrimSpace(st.BotID)] = struct{}{}
		}
	}
	if !maxHLC.IsZero() && maxHLC.Compare(h.meshBotReadSyncCursor) > 0 {
		h.meshBotReadSyncCursor = maxHLC
	}
	for botID := range changedBots {
		h.BroadcastBotReadState(botID)
	}
}

// TotalUnreadBadgeCount computes the server-side aggregate badge count for push
// notifications: sum of per-bot unread counts (counting manual-unread bots with
// 0 unread messages as 1) plus pending interactive items (takeovers, approvals,
// questions, secrets).
func (h *Hub) TotalUnreadBadgeCount() int {
	if h == nil {
		return 1
	}
	total := 0
	if h.store != nil {
		var stackBotIDs [16]string
		h.lanesMu.RLock()
		var botIDs []string
		if len(h.order) <= len(stackBotIDs) {
			botIDs = stackBotIDs[:len(h.order)]
		} else {
			botIDs = make([]string, len(h.order))
		}
		copy(botIDs, h.order)
		h.lanesMu.RUnlock()
		for _, botID := range botIDs {
			sum, err := h.store.GetBotUnreadSummary(botID)
			if err != nil {
				continue
			}
			if sum.UnreadCount > 0 {
				total += sum.UnreadCount
			} else if sum.ManualUnread {
				total++
			}
		}
	}
	total += h.countTakeovers()
	total += h.countApprovals()
	total += h.countQuestions()
	total += h.countSecrets()
	if total < 1 {
		return 1
	}
	return total
}
