package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/eventlog"
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"
)

const (
	meshWorkloadLeaseStream    = "workload:leases"
	meshWorkloadLeaseEventKind = "workload.lease.updated"
	defaultWorkloadLeaseTTL    = 3 * time.Minute
	minWorkloadLeaseTTL        = 15 * time.Second
	maxWorkloadLeaseTTL        = 24 * time.Hour
)

type WorkloadLease struct {
	Key           string            `json:"key"`
	BotID         string            `json:"botId,omitempty"`
	OwnerHostID   string            `json:"ownerHostId"`
	OwnerHostName string            `json:"ownerHostName,omitempty"`
	PID           int               `json:"pid,omitempty"`
	Summary       string            `json:"summary,omitempty"`
	Metadata      map[string]string `json:"metadata,omitempty"`
	State         string            `json:"state"`
	UpdatedAt     string            `json:"updatedAt"`
	ExpiresAt     string            `json:"expiresAt"`
}

type ClaimWorkloadRequest struct {
	Key      string            `json:"key"`
	BotID    string            `json:"botId,omitempty"`
	PID      int               `json:"pid,omitempty"`
	TTLSec   int               `json:"ttlSec,omitempty"`
	Summary  string            `json:"summary,omitempty"`
	Metadata map[string]string `json:"metadata,omitempty"`
}

func (h *Hub) SetPostExecutionSyncHook(fn func(botID string)) {
	if h == nil {
		return
	}
	h.postExecSyncMu.Lock()
	h.onPostExecSync = fn
	h.postExecSyncMu.Unlock()
}

func (h *Hub) TriggerPostExecutionSync(botID string) {
	if h == nil {
		return
	}
	h.postExecSyncMu.RLock()
	fn := h.onPostExecSync
	h.postExecSyncMu.RUnlock()
	if fn != nil {
		fn(strings.TrimSpace(botID))
	}
}

func clampWorkloadTTL(ttlSec int) time.Duration {
	if ttlSec <= 0 {
		return defaultWorkloadLeaseTTL
	}
	d := time.Duration(ttlSec) * time.Second
	if d < minWorkloadLeaseTTL {
		return minWorkloadLeaseTTL
	}
	if d > maxWorkloadLeaseTTL {
		return maxWorkloadLeaseTTL
	}
	return d
}

func (h *Hub) localHostDisplayName() string {
	if h == nil {
		return "local"
	}
	h.lanesMu.RLock()
	var name string
	if h.cfg != nil && h.cfg.Node != nil {
		name = strings.TrimSpace(h.cfg.Node.Name)
	}
	h.lanesMu.RUnlock()
	if name != "" {
		return name
	}
	return h.selfCanonicalScheduleID()
}

func cloneStringMap(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		k = strings.TrimSpace(k)
		if k != "" {
			out[k] = v
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func (h *Hub) persistWorkloadLease(ctx context.Context, lease WorkloadLease) error {
	if h == nil {
		return ErrHubClosed
	}
	h.workloadMu.Lock()
	if h.workloadLeases == nil {
		h.workloadLeases = make(map[string]WorkloadLease)
	}
	h.workloadLeases[lease.Key] = lease
	h.workloadMu.Unlock()

	if evLog := h.EventLog(); evLog != nil {
		raw, err := json.Marshal(lease)
		if err != nil {
			return err
		}
		if ctx == nil {
			ctx = context.Background()
		}
		wctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		if _, err := evLog.AppendLocal(wctx, meshWorkloadLeaseStream, meshWorkloadLeaseEventKind, raw); err == nil {
			h.notifyLocalSyncChange("eventlog", "")
		}
	}
	return nil
}

func (h *Hub) ClaimWorkload(ctx context.Context, req ClaimWorkloadRequest) (WorkloadLease, error) {
	key, err := config.NormalizeWorkloadKey(req.Key)
	if err != nil {
		return WorkloadLease{}, err
	}
	if key == "" {
		return WorkloadLease{}, fmt.Errorf("workload key is required")
	}
	now := time.Now().UTC()
	ttl := clampWorkloadTTL(req.TTLSec)
	lease := WorkloadLease{
		Key:           key,
		BotID:         strings.TrimSpace(req.BotID),
		OwnerHostID:   h.selfCanonicalScheduleID(),
		OwnerHostName: h.localHostDisplayName(),
		PID:           req.PID,
		Summary:       strings.TrimSpace(req.Summary),
		Metadata:      cloneStringMap(req.Metadata),
		State:         "active",
		UpdatedAt:     now.Format(time.RFC3339Nano),
		ExpiresAt:     now.Add(ttl).Format(time.RFC3339Nano),
	}
	if err := h.persistWorkloadLease(ctx, lease); err != nil {
		return WorkloadLease{}, err
	}
	h.broadcast(Event{Type: "workload_updated", BotID: lease.BotID, Payload: lease})
	return lease, nil
}

func (h *Hub) HeartbeatWorkload(ctx context.Context, rawKey, botID string, ttlSec int, summary string) (WorkloadLease, error) {
	key, err := config.NormalizeWorkloadKey(rawKey)
	if err != nil || key == "" {
		return WorkloadLease{}, fmt.Errorf("invalid workload key %q", rawKey)
	}
	cur, has := h.loadLatestWorkloadLease(ctx, key)
	req := ClaimWorkloadRequest{
		Key:     key,
		BotID:   strings.TrimSpace(botID),
		TTLSec:  ttlSec,
		Summary: strings.TrimSpace(summary),
	}
	if has && strings.EqualFold(cur.OwnerHostID, h.selfCanonicalScheduleID()) {
		if req.BotID == "" {
			req.BotID = cur.BotID
		}
		if req.Summary == "" {
			req.Summary = cur.Summary
		}
		req.PID = cur.PID
		req.Metadata = cur.Metadata
	}
	return h.ClaimWorkload(ctx, req)
}

func (h *Hub) ReleaseWorkload(ctx context.Context, rawKey string) (WorkloadLease, error) {
	key, err := config.NormalizeWorkloadKey(rawKey)
	if err != nil || key == "" {
		return WorkloadLease{}, fmt.Errorf("invalid workload key %q", rawKey)
	}
	cur, _ := h.loadLatestWorkloadLease(ctx, key)
	now := time.Now().UTC()
	lease := WorkloadLease{
		Key:           key,
		BotID:         cur.BotID,
		OwnerHostID:   h.selfCanonicalScheduleID(),
		OwnerHostName: h.localHostDisplayName(),
		Summary:       cur.Summary,
		State:         "released",
		UpdatedAt:     now.Format(time.RFC3339Nano),
		ExpiresAt:     now.Format(time.RFC3339Nano),
	}
	if err := h.persistWorkloadLease(ctx, lease); err != nil {
		return WorkloadLease{}, err
	}
	h.broadcast(Event{Type: "workload_updated", BotID: lease.BotID, Payload: lease})
	if lease.BotID != "" {
		h.TriggerPostExecutionSync(lease.BotID)
	}
	return lease, nil
}

func parseLeaseTime(raw string) time.Time {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t.UTC()
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t.UTC()
	}
	return time.Time{}
}

func (h *Hub) isLeaseActive(lease WorkloadLease, now time.Time) bool {
	if strings.TrimSpace(lease.Key) == "" || strings.ToLower(strings.TrimSpace(lease.State)) != "active" {
		return false
	}
	exp := parseLeaseTime(lease.ExpiresAt)
	if exp.IsZero() || !exp.After(now) {
		return false
	}
	if lease.PID > 0 && strings.EqualFold(strings.TrimSpace(lease.OwnerHostID), strings.TrimSpace(h.selfCanonicalScheduleID())) {
		if !isLocalPIDAlive(lease.PID) {
			return false
		}
	}
	return true
}

func (h *Hub) loadLatestWorkloadLease(ctx context.Context, key string) (WorkloadLease, bool) {
	if h == nil || key == "" {
		return WorkloadLease{}, false
	}
	var best WorkloadLease
	var bestTime time.Time
	has := false
	consider := func(cand WorkloadLease) {
		if strings.TrimSpace(cand.Key) == "" {
			return
		}
		t := parseLeaseTime(cand.UpdatedAt)
		if !has || t.After(bestTime) {
			best = cand
			bestTime = t
			has = true
		}
	}

	h.workloadMu.RLock()
	if cur, ok := h.workloadLeases[key]; ok {
		consider(cur)
	}
	h.workloadMu.RUnlock()

	if evLog := h.EventLog(); evLog != nil {
		if ctx == nil {
			ctx = context.Background()
		}
		qctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		events, err := evLog.QueryStream(qctx, meshWorkloadLeaseStream, eventlog.HLC{}, 0)
		if err == nil {
			for _, ev := range events {
				var cand WorkloadLease
				if json.Unmarshal(ev.Payload, &cand) == nil && strings.EqualFold(strings.TrimSpace(cand.Key), key) {
					consider(cand)
				}
			}
		}
	}
	return best, has
}

func (h *Hub) ListActiveWorkloads(ctx context.Context, filterBotID string) []WorkloadLease {
	if h == nil {
		return nil
	}
	latestByKey := make(map[string]WorkloadLease)
	consider := func(cand WorkloadLease) {
		k := strings.TrimSpace(cand.Key)
		if k == "" {
			return
		}
		prev, ok := latestByKey[k]
		if !ok || parseLeaseTime(cand.UpdatedAt).After(parseLeaseTime(prev.UpdatedAt)) {
			latestByKey[k] = cand
		}
	}

	h.workloadMu.RLock()
	for _, l := range h.workloadLeases {
		consider(l)
	}
	h.workloadMu.RUnlock()

	if evLog := h.EventLog(); evLog != nil {
		if ctx == nil {
			ctx = context.Background()
		}
		qctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		if events, qerr := evLog.QueryStream(qctx, meshWorkloadLeaseStream, eventlog.HLC{}, 0); qerr == nil {
			for _, ev := range events {
				var cand WorkloadLease
				if json.Unmarshal(ev.Payload, &cand) == nil {
					consider(cand)
				}
			}
		}
	}

	now := time.Now().UTC()
	wantBot := strings.TrimSpace(filterBotID)
	out := make([]WorkloadLease, 0, len(latestByKey))
	for _, lease := range latestByKey {
		if !h.isLeaseActive(lease, now) {
			continue
		}
		if wantBot != "" && !strings.EqualFold(strings.TrimSpace(lease.BotID), wantBot) {
			continue
		}
		out = append(out, lease)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Key < out[j].Key
	})
	return out
}

func (h *Hub) ResolveWorkloadOwner(ctx context.Context, rawKey string) (*WorkloadLease, bool, bool) {
	if h == nil {
		return nil, false, false
	}
	key := strings.TrimSpace(rawKey)
	if key == "" {
		return nil, false, false
	}
	lease, ok := h.loadLatestWorkloadLease(ctx, key)
	if !ok || !h.isLeaseActive(lease, time.Now().UTC()) {
		return nil, false, false
	}
	isLocal, isOnline, _ := h.ResolveRoutineTargetDevice(ctx, lease.OwnerHostID)
	cp := lease
	return &cp, isLocal, isOnline
}
