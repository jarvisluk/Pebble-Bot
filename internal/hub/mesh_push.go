package hub

import (
	"bot-hub/internal/eventlog"
	"bot-hub/internal/protocol"
	"bot-hub/internal/state"
	"context"
	"encoding/json"
	"log"
	"strings"
	"time"
)

const meshPushDevicesStreamID, meshPushDeviceUpsertedKind, meshPushDeviceDeletedKind, meshPushActivityTokenKind, meshPushDedupStreamPrefix, meshPushAlertSentKind = "mesh:push_devices", "push.device.upserted", "push.device.deleted", "push.activity_token.updated", "mesh:push_dedup:", "push.alert.sent"

type meshPushDeviceEvent struct {
	OriginHost  string            `json:"originHost,omitempty"`
	UpdatedAt   string            `json:"updatedAt,omitempty"`
	DeviceID    string            `json:"deviceId,omitempty"`
	Device      *state.PushDevice `json:"device,omitempty"`
	ActivityKey string            `json:"activityKey,omitempty"`
	Token       string            `json:"token,omitempty"`
}
type meshPushDedupEvent struct {
	OriginHost string `json:"originHost,omitempty"`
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
		for _, ev := range events {
			var rec meshPushDedupEvent
			if json.Unmarshal(ev.Payload, &rec) != nil {
				continue
			}
			if ts, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(rec.SentAt)); err == nil && now.Sub(ts) <= window {
				return false
			}
		}
	} else {
		log.Printf("[mesh-push] query dedup stream failed key=%s: %v", key, err)
	}
	raw, err := json.Marshal(meshPushDedupEvent{OriginHost: h.selfCanonicalScheduleID(), SentAt: now.Format(time.RFC3339Nano)})
	if err != nil {
		return true
	}
	if _, err := evLog.AppendLocal(qCtx, streamID, meshPushAlertSentKind, raw); err != nil {
		log.Printf("[mesh-push] append dedup event failed key=%s: %v", key, err)
	} else {
		h.notifyLocalSyncChange("eventlog", "")
	}
	return true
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
	qCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	events, err := evLog.QueryStream(qCtx, meshPushDevicesStreamID, h.meshPushSyncCursor, 0)
	if err != nil || len(events) == 0 {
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
		if strings.EqualFold(strings.TrimSpace(rec.OriginHost), selfHost) {
			continue
		}
		switch ev.Kind {
		case meshPushDeviceUpsertedKind:
			zzIf(rec.Device != nil && strings.TrimSpace(rec.Device.DeviceID) != "", func() { _ = h.store.UpsertPushDevice(*rec.Device) })
		case meshPushActivityTokenKind:
			if strings.TrimSpace(rec.DeviceID) != "" && strings.TrimSpace(rec.ActivityKey) != "" {
				if err := h.store.SetPushActivityToken(rec.DeviceID, rec.ActivityKey, rec.Token); err == nil && h.push != nil {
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
