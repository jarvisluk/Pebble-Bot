package hub

import (
	"bot-hub/internal/eventlog"
	"bot-hub/internal/protocol"
	"bot-hub/internal/state"
	"context"
	"encoding/json"
	"strings"
	"time"
)

const (
	meshPushDevicesStreamID     = "mesh:push_devices"
	meshPushDeviceUpsertedKind  = "push.device.upserted"
	meshPushDeviceDeletedKind   = "push.device.deleted"
	meshPushActivityTokenKind   = "push.activity_token.updated"
	meshPushDedupStreamPrefix   = "mesh:push_dedup:"
	meshPushAlertSentKind       = "push.alert.sent"
)

type meshPushDeviceEvent struct {
	OriginHost  string           `json:"originHost,omitempty"`
	UpdatedAt   string           `json:"updatedAt,omitempty"`
	DeviceID    string           `json:"deviceId,omitempty"`
	Device      *state.PushDevice `json:"device,omitempty"`
	ActivityKey string           `json:"activityKey,omitempty"`
	Token       string           `json:"token,omitempty"`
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
	if window <= 0 {
		window = 30 * time.Second
	}
	if ctx == nil {
		ctx = context.Background()
	}
	qCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()

	streamID := meshPushDedupStreamPrefix + key
	now := time.Now().UTC()
	if events, err := evLog.QueryStream(qCtx, streamID, eventlog.HLC{}, 0); err == nil {
		for _, ev := range events {
			var rec meshPushDedupEvent
			if json.Unmarshal(ev.Payload, &rec) != nil {
				continue
			}
			ts, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(rec.SentAt))
			if err == nil && now.Sub(ts) <= window {
				return false
			}
		}
	}
	raw, err := json.Marshal(meshPushDedupEvent{
		OriginHost: h.selfCanonicalScheduleID(),
		SentAt:     now.Format(time.RFC3339Nano),
	})
	if err != nil {
		return true
	}
	_, _ = evLog.AppendLocal(qCtx, streamID, meshPushAlertSentKind, raw)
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
	raw, err := json.Marshal(meshPushDeviceEvent{
		OriginHost: h.selfCanonicalScheduleID(),
		UpdatedAt:  time.Now().UTC().Format(time.RFC3339Nano),
		DeviceID:   strings.TrimSpace(d.DeviceID),
		Device:     &cp,
	})
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, _ = evLog.AppendLocal(ctx, meshPushDevicesStreamID, meshPushDeviceUpsertedKind, raw)
}

func (h *Hub) publishMeshPushActivityToken(deviceID, activityKey, token string) {
	if h == nil {
		return
	}
	evLog := h.EventLog()
	if evLog == nil {
		return
	}
	raw, err := json.Marshal(meshPushDeviceEvent{
		OriginHost:  h.selfCanonicalScheduleID(),
		UpdatedAt:   time.Now().UTC().Format(time.RFC3339Nano),
		DeviceID:    strings.TrimSpace(deviceID),
		ActivityKey: strings.TrimSpace(activityKey),
		Token:       strings.TrimSpace(token),
	})
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, _ = evLog.AppendLocal(ctx, meshPushDevicesStreamID, meshPushActivityTokenKind, raw)
}

func (h *Hub) publishMeshPushDeviceDelete(deviceID string) {
	if h == nil {
		return
	}
	evLog := h.EventLog()
	if evLog == nil {
		return
	}
	raw, err := json.Marshal(meshPushDeviceEvent{
		OriginHost: h.selfCanonicalScheduleID(),
		UpdatedAt:  time.Now().UTC().Format(time.RFC3339Nano),
		DeviceID:   strings.TrimSpace(deviceID),
	})
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, _ = evLog.AppendLocal(ctx, meshPushDevicesStreamID, meshPushDeviceDeletedKind, raw)
}

func (h *Hub) SyncMeshPushDevices(ctx context.Context) {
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
	qCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()

	events, err := evLog.QueryStream(qCtx, meshPushDevicesStreamID, eventlog.HLC{}, 0)
	if err != nil || len(events) == 0 {
		return
	}
	selfHost := h.selfCanonicalScheduleID()
	for _, ev := range events {
		var rec meshPushDeviceEvent
		if json.Unmarshal(ev.Payload, &rec) != nil {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(rec.OriginHost), selfHost) {
			continue
		}
		switch ev.Kind {
		case meshPushDeviceUpsertedKind:
			if rec.Device != nil && strings.TrimSpace(rec.Device.DeviceID) != "" {
				_ = h.store.UpsertPushDevice(*rec.Device)
			}
		case meshPushActivityTokenKind:
			if strings.TrimSpace(rec.DeviceID) != "" && strings.TrimSpace(rec.ActivityKey) != "" {
				_ = h.store.SetPushActivityToken(rec.DeviceID, rec.ActivityKey, rec.Token)
			}
		case meshPushDeviceDeletedKind:
			if strings.TrimSpace(rec.DeviceID) != "" {
				_ = h.store.DeletePushDevice(rec.DeviceID)
			}
		}
	}
}
