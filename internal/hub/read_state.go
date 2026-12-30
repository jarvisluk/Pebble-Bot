package hub

import (
	"bot-hub/internal/eventlog"
	"bot-hub/internal/state"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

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
	if _, err := evLog.AppendLocal(ctx, meshBotReadStateStreamID, meshBotReadStateUpdatedKind, raw); err == nil {
		h.notifyLocalSyncChange("eventlog", "")
	}
}

// MarkBotRead updates the bot's read cursor (or manual unread flag), persists it
// in SQLite, replicates via Mesh EventLog, and broadcasts a local SSE bot_read event.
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
		h.BroadcastLocalSSE("bot_read", botID, payload)
	}
	return payload, nil
}

// SyncMeshBotReadState replays replicated bot_read_state events from peers and
// applies monotonic max-merge / LWW rules locally, broadcasting local SSE bot_read
// events whenever a bot's effective state changes.
func (h *Hub) SyncMeshBotReadState(ctx context.Context) {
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
	qCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	events, err := evLog.QueryStream(qCtx, meshBotReadStateStreamID, h.meshBotReadSyncCursor, 0)
	if err != nil || len(events) == 0 {
		return
	}
	selfHost := h.selfCanonicalScheduleID()
	isColdReplay := h.meshBotReadSyncCursor.IsZero()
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
		if !h.hasBot(botID) {
			continue
		}
		if sum, err := h.store.GetBotUnreadSummary(botID); err == nil {
			h.BroadcastLocalSSE("bot_read", botID, unreadSummaryToPayload(sum))
		}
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
