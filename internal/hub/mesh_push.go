package hub

import (
	"bot-hub/internal/eventlog"
	"bot-hub/internal/protocol"
	"bot-hub/internal/state"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"
)

const (
	meshPushDevicesStreamID           = "mesh:push_devices"
	meshPushDeviceUpsertedKind        = "push.device.upserted"
	meshPushDeviceDeletedKind         = "push.device.deleted"
	meshPushActivityTokenKind         = "push.activity_token.updated"
	meshPushTokenClearedKind          = "push.token.cleared"
	meshPushDedupStreamPrefix         = "mesh:push_dedup:"
	meshPushAlertSentKind             = "push.alert.sent"
	meshPushAlertReleasedKind         = "push.alert.released"
	syncedMessagePushMaxAge           = 2 * time.Minute
	meshQuotaAlertStateStreamID     = "mesh:quota_alert_state"
	meshQuotaAlertStateUpsertedKind = "quota.alert_state.upserted"
	meshQuotaAlertDispatchKind      = "quota.alert_dispatch.recorded"
)

type meshQuotaAlertStateEvent struct {
	OriginHost string                `json:"originHost,omitempty"`
	UpdatedAt  string                `json:"updatedAt,omitempty"`
	State      state.QuotaAlertState `json:"state"`
}

type meshQuotaAlertDispatchEvent struct {
	OriginHost string                   `json:"originHost,omitempty"`
	UpdatedAt  string                   `json:"updatedAt,omitempty"`
	Dispatch   state.QuotaAlertDispatch `json:"dispatch"`
}

type meshPushDeviceEvent struct {
	OriginHost    string            `json:"originHost,omitempty"`
	UpdatedAt     string            `json:"updatedAt,omitempty"`
	DeviceID      string            `json:"deviceId,omitempty"`
	Device        *state.PushDevice `json:"device,omitempty"`
	Field         string            `json:"field,omitempty"`
	ActivityKey   string            `json:"activityKey,omitempty"`
	Token         string            `json:"token,omitempty"`
	ExpectedToken string            `json:"expectedToken,omitempty"`
}
type meshPushDedupEvent struct {
	OriginHost string `json:"originHost,omitempty"`
	ClaimID    string `json:"claimId,omitempty"`
	SentAt     string `json:"sentAt"`
}

func (h *Hub) shouldDispatchPush(_ context.Context) bool {
	if h == nil {
		return false
	}
	tier, _, _ := h.localMeshNodePermissions()
	return tier != protocol.PeerPriorityClientOnly
}
func (h *Hub) claimMeshPushAlert(ctx context.Context, dedupKey string, window time.Duration) bool {
	if h == nil {
		return true
	}
	key := strings.TrimSpace(dedupKey)
	if key == "" {
		return true
	}
	evLog := h.EventLog()
	if evLog == nil {
		return true
	}
	zzIf(window <= 0, func() { window = 30 * time.Second })
	zzIf(ctx == nil, func() { ctx = context.Background() })
	qCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	h.meshPushDedupMu.Lock()
	defer h.meshPushDedupMu.Unlock()
	streamID, now := meshPushDedupStreamPrefix+key, time.Now().UTC()
	if events, err := evLog.QueryStream(qCtx, streamID, eventlog.HLC{}, 0); err == nil {
		var released map[string]struct{}
		for _, ev := range events {
			if ev.Kind != meshPushAlertReleasedKind {
				continue
			}
			var rec meshPushDedupEvent
			if json.Unmarshal(ev.Payload, &rec) == nil {
				if cid := strings.TrimSpace(rec.ClaimID); cid != "" {
					if released == nil {
						released = make(map[string]struct{}, 2)
					}
					released[cid] = struct{}{}
				}
			}
		}
		for _, ev := range events {
			if ev.Kind != "" && ev.Kind != meshPushAlertSentKind {
				continue
			}
			var rec meshPushDedupEvent
			if json.Unmarshal(ev.Payload, &rec) != nil {
				continue
			}
			if cid := strings.TrimSpace(rec.ClaimID); cid != "" {
				if _, isRel := released[cid]; isRel {
					continue
				}
			}
			if ts, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(rec.SentAt)); err == nil && now.Sub(ts) <= window {
				return false
			}
		}
	} else {
		log.Printf("[mesh-push] query dedup stream failed key=%s: %v", key, err)
	}
	selfHost := h.selfCanonicalScheduleID()
	h.meshPushClaimSeq++
	claimID := fmt.Sprintf("%s:%d:%d", selfHost, now.UnixNano(), h.meshPushClaimSeq)
	raw, err := json.Marshal(meshPushDedupEvent{OriginHost: selfHost, ClaimID: claimID, SentAt: now.Format(time.RFC3339Nano)})
	if err != nil {
		return true
	}
	if _, err := evLog.AppendLocal(qCtx, streamID, meshPushAlertSentKind, raw); err != nil {
		log.Printf("[mesh-push] append dedup event failed key=%s: %v", key, err)
	} else {
		if h.meshPushLastClaim == nil {
			h.meshPushLastClaim = make(map[string]string, 16)
		}
		h.meshPushLastClaim[key] = claimID
		h.notifyLocalSyncChange("eventlog", "")
	}
	return true
}
func (h *Hub) releaseMeshPushAlert(ctx context.Context, dedupKey string) {
	if h == nil {
		return
	}
	key := strings.TrimSpace(dedupKey)
	if key == "" {
		return
	}
	evLog := h.EventLog()
	if evLog == nil {
		return
	}
	zzIf(ctx == nil, func() { ctx = context.Background() })
	qCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	h.meshPushDedupMu.Lock()
	defer h.meshPushDedupMu.Unlock()
	claimID := strings.TrimSpace(h.meshPushLastClaim[key])
	if claimID == "" {
		return
	}
	delete(h.meshPushLastClaim, key)
	now := time.Now().UTC()
	raw, err := json.Marshal(meshPushDedupEvent{OriginHost: h.selfCanonicalScheduleID(), ClaimID: claimID, SentAt: now.Format(time.RFC3339Nano)})
	if err != nil {
		return
	}
	if _, err := evLog.AppendLocal(qCtx, meshPushDedupStreamPrefix+key, meshPushAlertReleasedKind, raw); err != nil {
		log.Printf("[mesh-push] append dedup release event failed key=%s: %v", key, err)
	} else {
		h.notifyLocalSyncChange("eventlog", "")
	}
}
func (h *Hub) NotifySyncedMessagePush(msg state.ChatMessage) {
	if h == nil || h.push == nil || !h.push.IsConfigured() {
		return
	}
	if strings.TrimSpace(msg.ID) == "" || strings.TrimSpace(msg.BotID) == "" || !strings.EqualFold(msg.Role, "assistant") {
		return
	}
	if origin := strings.TrimSpace(msg.OriginHost); origin != "" && strings.EqualFold(origin, strings.TrimSpace(h.HostID())) {
		return
	}
	tsStr := strings.TrimSpace(msg.CreatedAt)
	if tsStr == "" {
		return
	}
	ts, err := time.Parse(time.RFC3339Nano, tsStr)
	if err != nil {
		ts, err = time.Parse(time.RFC3339, tsStr)
	}
	if err != nil {
		return
	}
	age := h.now().Sub(ts)
	if age > syncedMessagePushMaxAge || age < -syncedMessagePushMaxAge {
		return
	}
	h.push.EnqueueSyncedMessage(msg.BotID, msg)
}
func (h *Hub) publishMeshPushDeviceUpsert(d state.PushDevice) {
	if h == nil {
		return
	}
	evLog := h.EventLog()
	if evLog == nil {
		return
	}
	cp := d
	raw, err := json.Marshal(meshPushDeviceEvent{OriginHost: h.selfCanonicalScheduleID(), UpdatedAt: time.Now().UTC().Format(time.RFC3339Nano), DeviceID: strings.TrimSpace(d.DeviceID), Device: &cp})
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := evLog.AppendLocal(ctx, meshPushDevicesStreamID, meshPushDeviceUpsertedKind, raw); err == nil {
		h.notifyLocalSyncChange("eventlog", "")
	}
}
func (h *Hub) publishMeshPushActivityToken(deviceID, activityKey, token string) {
	if h == nil {
		return
	}
	evLog := h.EventLog()
	if evLog == nil {
		return
	}
	raw, err := json.Marshal(meshPushDeviceEvent{OriginHost: h.selfCanonicalScheduleID(), UpdatedAt: time.Now().UTC().Format(time.RFC3339Nano), DeviceID: strings.TrimSpace(deviceID), ActivityKey: strings.TrimSpace(activityKey), Token: strings.TrimSpace(token)})
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := evLog.AppendLocal(ctx, meshPushDevicesStreamID, meshPushActivityTokenKind, raw); err == nil {
		h.notifyLocalSyncChange("eventlog", "")
	}
}
func (h *Hub) publishMeshPushDeviceDelete(deviceID string) {
	if h == nil {
		return
	}
	evLog := h.EventLog()
	if evLog == nil {
		return
	}
	raw, err := json.Marshal(meshPushDeviceEvent{OriginHost: h.selfCanonicalScheduleID(), UpdatedAt: time.Now().UTC().Format(time.RFC3339Nano), DeviceID: strings.TrimSpace(deviceID)})
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := evLog.AppendLocal(ctx, meshPushDevicesStreamID, meshPushDeviceDeletedKind, raw); err == nil {
		h.notifyLocalSyncChange("eventlog", "")
	}
}
func (h *Hub) publishMeshPushTokenClear(deviceID, field, activityKey, expectedToken string) {
	if h == nil {
		return
	}
	id := strings.TrimSpace(deviceID)
	f := strings.TrimSpace(field)
	expected := strings.TrimSpace(expectedToken)
	key := strings.TrimSpace(activityKey)
	if id == "" || f == "" || expected == "" || (f == "activity" && key == "") {
		return
	}
	evLog := h.EventLog()
	if evLog == nil {
		return
	}
	raw, err := json.Marshal(meshPushDeviceEvent{
		OriginHost:    h.selfCanonicalScheduleID(),
		UpdatedAt:     time.Now().UTC().Format(time.RFC3339Nano),
		DeviceID:      id,
		Field:         f,
		ActivityKey:   key,
		ExpectedToken: expected,
	})
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := evLog.AppendLocal(ctx, meshPushDevicesStreamID, meshPushTokenClearedKind, raw); err == nil {
		h.notifyLocalSyncChange("eventlog", "")
	}
}
// classifyMeshEventSyncStreams inspects ReceivedEvents in O(k) to determine
// which control-plane mesh streams actually received updates, avoiding full-stream
// SQLite scans and redundant upserts on ordinary chat/task event syncs.
func classifyMeshEventSyncStreams(stats eventlog.ReconcileStats) (needSchedule, needEmbed, needPush, needTrash bool) {
	if stats.Received <= 0 {
		return false, false, false, false
	}
	if len(stats.ReceivedEvents) == 0 {
		return true, true, true, true
	}
	for i := range stats.ReceivedEvents {
		switch stats.ReceivedEvents[i].StreamID {
		case meshDeviceScheduleStreamID:
			needSchedule = true
		case meshMemoryEmbedStreamID:
			needEmbed = true
		case meshPushDevicesStreamID:
			needPush = true
		case meshBotTrashStreamID:
			needTrash = true
		}
		if needSchedule && needEmbed && needPush && needTrash {
			return true, true, true, true
		}
	}
	return needSchedule, needEmbed, needPush, needTrash
}

func (h *Hub) SyncMeshPushDevices(ctx context.Context) {
	h.SyncMeshPushDevicesFromStats(ctx, eventlog.ReconcileStats{})
}

func (h *Hub) SyncMeshPushDevicesFromStats(ctx context.Context, stats eventlog.ReconcileStats) {
	if h == nil || h.store == nil {
		return
	}
	evLog := h.EventLog()
	if evLog == nil {
		return
	}
	zzIf(ctx == nil, func() { ctx = context.Background() })
	h.meshPushSyncMu.Lock()
	defer h.meshPushSyncMu.Unlock()
	if h.meshPushSyncLog != nil && h.meshPushSyncLog != evLog {
		h.meshPushSyncCursor = eventlog.HLC{}
		h.meshPushSyncInit = false
	}
	h.meshPushSyncLog = evLog
	warm := h.meshPushSyncInit || !h.meshPushSyncCursor.IsZero()
	isColdReplay := !warm
	var events []eventlog.Event
	if warm && len(stats.ReceivedEvents) > 0 && !stats.Partial {
		events = extractStreamEventsSorted(stats.ReceivedEvents, meshPushDevicesStreamID)
	} else {
		qCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		queryCursor := meshStreamQueryCursor(h.meshPushSyncCursor, warm, stats)
		var err error
		events, err = evLog.QueryStream(qCtx, meshPushDevicesStreamID, queryCursor, 0)
		if err != nil {
			return
		}
		h.meshPushSyncInit = true
	}
	if len(events) == 0 {
		return
	}
	selfHost := h.selfCanonicalScheduleID()
	maxHLC := h.meshPushSyncCursor
	for _, ev := range events {
		if ev.HLC.Compare(maxHLC) > 0 {
			maxHLC = ev.HLC
		}
		var rec meshPushDeviceEvent
		if json.Unmarshal(ev.Payload, &rec) != nil {
			continue
		}
		isSelf := strings.EqualFold(strings.TrimSpace(rec.OriginHost), selfHost)
		if ev.Kind == meshPushTokenClearedKind {
			// Always apply token clear events (even self-origin) via CAS so cold
			// replay after restart cannot resurrect a token previously cleared
			// locally while newer tokens remain untouched.
			if strings.TrimSpace(rec.DeviceID) != "" && strings.TrimSpace(rec.Field) != "" && strings.TrimSpace(rec.ExpectedToken) != "" {
				_, _ = h.store.ClearInvalidPushTokenCAS(rec.DeviceID, rec.Field, rec.ActivityKey, rec.ExpectedToken)
			}
			continue
		}
		if isSelf && !isColdReplay {
			continue
		}
		switch ev.Kind {
		case meshPushDeviceUpsertedKind:
			zzIf(rec.Device != nil && strings.TrimSpace(rec.Device.DeviceID) != "", func() { _, _ = h.store.UpsertPushDeviceChanged(*rec.Device) })
		case meshPushActivityTokenKind:
			if strings.TrimSpace(rec.DeviceID) != "" && strings.TrimSpace(rec.ActivityKey) != "" {
				if changed, err := h.store.SetPushActivityTokenChanged(rec.DeviceID, rec.ActivityKey, rec.Token); err == nil && changed && !isSelf && h.push != nil {
					h.push.OnActivityTokenRegistered(rec.DeviceID, rec.ActivityKey, rec.Token)
				}
			}
		case meshPushDeviceDeletedKind:
			zzIf(strings.TrimSpace(rec.DeviceID) != "", func() { _ = h.store.DeletePushDevice(rec.DeviceID) })
		}
	}
	if !maxHLC.IsZero() && maxHLC.Compare(h.meshPushSyncCursor) > 0 {
		h.meshPushSyncCursor = maxHLC
	}
}

func hasMeshQuotaAlertStateEvents(stats eventlog.ReconcileStats) bool {
	if stats.Received <= 0 {
		return false
	}
	if len(stats.ReceivedEvents) == 0 {
		return true
	}
	for i := range stats.ReceivedEvents {
		if stats.ReceivedEvents[i].StreamID == meshQuotaAlertStateStreamID {
			return true
		}
	}
	return false
}

func (h *Hub) publishMeshQuotaAlertState(st state.QuotaAlertState) {
	if h == nil || strings.TrimSpace(st.AccountKey) == "" || strings.TrimSpace(st.BucketID) == "" {
		return
	}
	evLog := h.EventLog()
	if evLog == nil {
		return
	}
	raw, err := json.Marshal(meshQuotaAlertStateEvent{
		OriginHost: h.selfCanonicalScheduleID(),
		UpdatedAt:  time.Now().UTC().Format(state.FixedWidthUTCFormat),
		State:      st,
	})
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := evLog.AppendLocal(ctx, meshQuotaAlertStateStreamID, meshQuotaAlertStateUpsertedKind, raw); err == nil {
		h.notifyLocalSyncChange("eventlog", "")
	}
}

func (h *Hub) publishMeshQuotaAlertDispatch(rec state.QuotaAlertDispatch) {
	if h == nil || strings.TrimSpace(rec.AccountKey) == "" || strings.TrimSpace(rec.BucketID) == "" || strings.TrimSpace(rec.Kind) == "" {
		return
	}
	evLog := h.EventLog()
	if evLog == nil {
		return
	}
	raw, err := json.Marshal(meshQuotaAlertDispatchEvent{
		OriginHost: h.selfCanonicalScheduleID(),
		UpdatedAt:  time.Now().UTC().Format(state.FixedWidthUTCFormat),
		Dispatch:   rec,
	})
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := evLog.AppendLocal(ctx, meshQuotaAlertStateStreamID, meshQuotaAlertDispatchKind, raw); err == nil {
		h.notifyLocalSyncChange("eventlog", "")
	}
}

// SyncMeshQuotaAlertState replays replicated quota alert state events from peers
// so a newly elected schedule leader continues alert hysteresis and daily caps
// without sending duplicate notifications.
func (h *Hub) SyncMeshQuotaAlertState(ctx context.Context) {
	h.SyncMeshQuotaAlertStateFromStats(ctx, eventlog.ReconcileStats{})
}

func (h *Hub) SyncMeshQuotaAlertStateFromStats(ctx context.Context, stats eventlog.ReconcileStats) {
	if h == nil || h.store == nil {
		return
	}
	evLog := h.EventLog()
	if evLog == nil {
		return
	}
	zzIf(ctx == nil, func() { ctx = context.Background() })
	h.meshQuotaAlertSyncMu.Lock()
	defer h.meshQuotaAlertSyncMu.Unlock()
	if h.meshQuotaAlertSyncLog != nil && h.meshQuotaAlertSyncLog != evLog {
		h.meshQuotaAlertSyncCursor = eventlog.HLC{}
		h.meshQuotaAlertSyncInit = false
	}
	h.meshQuotaAlertSyncLog = evLog
	warm := h.meshQuotaAlertSyncInit || !h.meshQuotaAlertSyncCursor.IsZero()
	var events []eventlog.Event
	if warm && len(stats.ReceivedEvents) > 0 && !stats.Partial {
		events = extractStreamEventsSorted(stats.ReceivedEvents, meshQuotaAlertStateStreamID)
	} else {
		qCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		queryCursor := meshStreamQueryCursor(h.meshQuotaAlertSyncCursor, warm, stats)
		var err error
		events, err = evLog.QueryStream(qCtx, meshQuotaAlertStateStreamID, queryCursor, 0)
		if err != nil {
			return
		}
		h.meshQuotaAlertSyncInit = true
	}
	if len(events) == 0 {
		return
	}
	selfHost := h.selfCanonicalScheduleID()
	maxHLC := h.meshQuotaAlertSyncCursor
	for _, ev := range events {
		if ev.HLC.Compare(maxHLC) > 0 {
			maxHLC = ev.HLC
		}
		switch ev.Kind {
		case meshQuotaAlertStateUpsertedKind:
			var rec meshQuotaAlertStateEvent
			if json.Unmarshal(ev.Payload, &rec) != nil {
				continue
			}
			if strings.EqualFold(strings.TrimSpace(rec.OriginHost), selfHost) {
				continue
			}
			st := rec.State
			if strings.TrimSpace(st.AccountKey) == "" || strings.TrimSpace(st.BucketID) == "" {
				continue
			}
			if cur, gErr := h.store.GetQuotaAlertState(st.AccountKey, st.BucketID); gErr == nil && cur != nil {
				curAt := strings.TrimSpace(cur.UpdatedAt)
				inAt := strings.TrimSpace(st.UpdatedAt)
				if curAt != "" && inAt != "" && inAt <= curAt {
					continue
				}
			}
			_ = h.store.UpsertQuotaAlertState(st)
		case meshQuotaAlertDispatchKind:
			var rec meshQuotaAlertDispatchEvent
			if json.Unmarshal(ev.Payload, &rec) != nil {
				continue
			}
			if strings.EqualFold(strings.TrimSpace(rec.OriginHost), selfHost) {
				continue
			}
			d := rec.Dispatch
			if strings.TrimSpace(d.AccountKey) == "" || strings.TrimSpace(d.BucketID) == "" || strings.TrimSpace(d.Kind) == "" || strings.TrimSpace(d.SentAt) == "" {
				continue
			}
			_ = h.store.RecordQuotaAlertDispatch(d)
		}
	}
	if !maxHLC.IsZero() && maxHLC.Compare(h.meshQuotaAlertSyncCursor) > 0 {
		h.meshQuotaAlertSyncCursor = maxHLC
		h.SyncSystemAlerts()
	}
}
