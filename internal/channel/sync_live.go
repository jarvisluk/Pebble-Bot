package channel

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"bot-hub/internal/config"
	"bot-hub/internal/desktop"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"bot-hub/internal/tunnel"
	"github.com/jarvisluk/pebble-kit/coalesce"
	"github.com/jarvisluk/pebble-kit/mesh"
)

const (
	defaultLiveSyncDebounce     = 6 * time.Millisecond
	defaultLiveSyncHeartbeat    = 5 * time.Second
	defaultLiveSyncReapInterval = 3 * time.Second
	liveSyncPushTimeout         = 2500 * time.Millisecond
	liveSyncPeerBaseCooldown    = 2 * time.Second
	liveSyncPeerMaxCooldown     = 15 * time.Second
	liveSyncFailureThreshold      = 2
	liveSyncMaxQueuedEvents       = 512
	liveSyncMaxInlineMessageBytes = 256 << 10
)

var liveSyncDroppedChunks atomic.Uint64

// LiveSyncDroppedChunks returns the cumulative count of turn_chunk/task_chunk
// (or overflow) events evicted when the live-sync queue reached
// liveSyncMaxQueuedEvents (512).
func LiveSyncDroppedChunks() uint64 {
	return liveSyncDroppedChunks.Load()
}

func resetLiveSyncDroppedChunks() {
	liveSyncDroppedChunks.Store(0)
}

type liveSyncEvent struct {
	Type      string          `json:"type"`
	BotID     string          `json:"botId,omitempty"`
	Payload   json.RawMessage `json:"payload"`
	hasActive bool            // cached bot_status IsActive() to avoid unmarshaling on coalesce
	active    bool
}

type liveSyncBatch struct {
	OriginHost      string                     `json:"originHost"`
	SentAt          int64                      `json:"sentAt"`
	Events          []liveSyncEvent            `json:"events,omitempty"`
	ActiveStates    []hub.RemoteBotLiveState   `json:"activeStates,omitempty"`
	ActiveTasks     []state.BotTask            `json:"activeTasks,omitempty"`
	ActiveSecrets   []hub.PendingSecretRequest `json:"activeSecrets,omitempty"`
	ActiveQuestions []hub.PendingQuestion      `json:"activeQuestions,omitempty"`
	ActiveApprovals []hub.PendingApproval      `json:"activeApprovals,omitempty"`
	ActiveTakeovers []desktop.TakeoverRequest  `json:"activeTakeovers,omitempty"`
	Reconcile       bool                       `json:"reconcile,omitempty"`
}

type liveSyncPending struct {
	events    []liveSyncEvent
	reconcile bool
}

type livePeerPayload struct {
	peer  config.SyncPeerConfig
	batch liveSyncBatch
	body  []byte // pre-marshaled JSON for the unmerged fast path
}

func (s *HTTPServer) liveSyncDebounce() time.Duration {
	if s != nil && s.liveSyncDebounceOverride > 0 {
		return s.liveSyncDebounceOverride
	}
	return defaultLiveSyncDebounce
}

func (s *HTTPServer) liveSyncHeartbeat() time.Duration {
	if s != nil && s.liveSyncHeartbeatOverride > 0 {
		return s.liveSyncHeartbeatOverride
	}
	return defaultLiveSyncHeartbeat
}

func (s *HTTPServer) liveSyncReapInterval() time.Duration {
	if s != nil && s.liveSyncReapOverride > 0 {
		return s.liveSyncReapOverride
	}
	return defaultLiveSyncReapInterval
}

func isMeshPeerURL(rawURL string) bool {
	cleanURL, _ := tunnel.ExtractTokenFromLink(strings.TrimSpace(rawURL))
	return tunnel.IsMeshURL(cleanURL)
}

func (s *HTTPServer) isMeshPeerConnected(mn *mesh.Node, pid mesh.PeerID) bool {
	return mn != nil && !pid.IsZero() && mn.PeerRemoteAddr(pid) != nil
}

// liveSyncMeshPeerState checks whether p is a Mesh-URL peer and whether it is
// currently connected on the local mesh node. Resolved peer IDs are cached by
// URL so repeated hot-path checks against offline peers do zero parsing and
// zero allocations.
func (s *HTTPServer) liveSyncMeshPeerState(p config.SyncPeerConfig) (meshPeer bool, connected bool) {
	if s == nil || s.hub == nil {
		return false, true
	}
	mn := s.hub.MeshNode()
	if mn == nil {
		return false, true
	}
	rawURL := p.URL
	s.liveSyncMu.Lock()
	pid, cached := s.liveSyncMeshIDCache[rawURL]
	s.liveSyncMu.Unlock()
	if cached {
		if pid.IsZero() {
			return false, true
		}
		return true, s.isMeshPeerConnected(mn, pid)
	}
	if !isMeshPeerURL(rawURL) {
		s.liveSyncMu.Lock()
		if s.liveSyncMeshIDCache == nil || len(s.liveSyncMeshIDCache) >= 256 {
			s.liveSyncMeshIDCache = make(map[string]mesh.PeerID, 8)
		}
		s.liveSyncMeshIDCache[rawURL] = mesh.ZeroPeerID
		s.liveSyncMu.Unlock()
		return false, true
	}
	resolved, ok := s.resolveKnownPeerMeshID(p)
	if !ok || resolved.IsZero() {
		return false, true
	}
	s.liveSyncMu.Lock()
	if s.liveSyncMeshIDCache == nil || len(s.liveSyncMeshIDCache) >= 256 {
		s.liveSyncMeshIDCache = make(map[string]mesh.PeerID, 8)
	}
	s.liveSyncMeshIDCache[rawURL] = resolved
	s.liveSyncMu.Unlock()
	return true, s.isMeshPeerConnected(mn, resolved)
}

func (s *HTTPServer) noteLiveSyncPeerOffline(peerID string) {
	if s == nil || peerID == "" {
		return
	}
	s.liveSyncMu.Lock()
	if s.liveSyncOfflinePeers == nil {
		s.liveSyncOfflinePeers = make(map[string]bool)
	}
	if s.liveSyncNeedsReconcile == nil {
		s.liveSyncNeedsReconcile = make(map[string]bool)
	}
	wasOffline := s.liveSyncOfflinePeers[peerID]
	s.liveSyncOfflinePeers[peerID] = true
	s.liveSyncNeedsReconcile[peerID] = true
	s.liveSyncMu.Unlock()
	if !wasOffline {
		log.Printf("[live-sync] peer=%s mesh disconnected; suppressing batches until reconnect", peerID)
	}
}

func (s *HTTPServer) hasOnlineLiveSyncPeer(peers []config.SyncPeerConfig) bool {
	hasOnline := false
	for _, p := range peers {
		if isMesh, connected := s.liveSyncMeshPeerState(p); isMesh && !connected {
			s.noteLiveSyncPeerOffline(p.ID)
			continue
		}
		hasOnline = true
	}
	return hasOnline
}

func (s *HTTPServer) buildLiveSyncReconcileBatch(events []liveSyncEvent) (liveSyncBatch, bool) {
	activeBots := s.hub.SnapshotActiveLocalLiveStates()
	activeTasks := s.hub.SnapshotActiveLocalLiveTasks()
	activeSecrets := s.hub.SnapshotActiveLocalSecrets()
	activeQuestions := s.hub.SnapshotActiveLocalQuestions()
	activeApprovals := s.hub.SnapshotActiveLocalApprovals()
	activeTakeovers := s.hub.SnapshotActiveLocalTakeovers()
	hasActive := len(activeBots) > 0 || len(activeTasks) > 0 || len(activeSecrets) > 0 || len(activeQuestions) > 0 || len(activeApprovals) > 0 || len(activeTakeovers) > 0
	return liveSyncBatch{
		OriginHost:      s.selfHostID(),
		SentAt:          time.Now().UnixMilli(),
		Events:          events,
		Reconcile:       true,
		ActiveStates:    activeBots,
		ActiveTasks:     activeTasks,
		ActiveSecrets:   activeSecrets,
		ActiveQuestions: activeQuestions,
		ActiveApprovals: activeApprovals,
		ActiveTakeovers: activeTakeovers,
	}, hasActive
}

func (s *HTTPServer) onLiveSyncMeshPeerDisconnected(pid mesh.PeerID) {
	if s == nil || s.hub == nil || pid.IsZero() {
		return
	}
	if peerCfg, ok := s.findConfiguredPeerByMeshID(pid); ok {
		s.noteLiveSyncPeerOffline(peerCfg.ID)
		return
	}
	if s.isMeshPeerTrusted(pid) {
		s.noteLiveSyncPeerOffline(pid.String())
	}
}

func (s *HTTPServer) onLiveSyncMeshPeerConnected(pid mesh.PeerID, peerCfg config.SyncPeerConfig, hasConfigured bool) {
	if s == nil || s.hub == nil || pid.IsZero() {
		return
	}
	if !hasConfigured {
		if !s.isMeshPeerTrusted(pid) {
			return
		}
		pidStr := pid.String()
		peerCfg = config.SyncPeerConfig{
			ID:       pidStr,
			Label:    pidStr[:min(12, len(pidStr))],
			URL:      "pebble://mesh/" + pidStr,
			Priority: 20,
		}
	}
	s.liveSyncMu.Lock()
	wasOffline := s.liveSyncOfflinePeers[peerCfg.ID]
	needsReconcile := s.liveSyncNeedsReconcile[peerCfg.ID]
	delete(s.liveSyncOfflinePeers, peerCfg.ID)
	delete(s.liveSyncPeerBackoff, peerCfg.ID)
	s.liveSyncMu.Unlock()
	if !wasOffline && !needsReconcile {
		return
	}
	enabled, _ := s.hub.SyncAutoConfig()
	ctx := s.serverBaseContext()
	if !enabled || ctx.Err() != nil {
		return
	}
	s.fleetObsMu.Lock()
	incompatible := s.fleetPeerObs[peerCfg.ID].Incompatible
	s.fleetObsMu.Unlock()
	if incompatible {
		return
	}
	if mn := s.hub.MeshNode(); mn != nil && !s.isMeshPeerConnected(mn, pid) {
		s.noteLiveSyncPeerOffline(peerCfg.ID)
		return
	}
	batch, hasActive := s.buildLiveSyncReconcileBatch(nil)
	body, err := json.Marshal(batch)
	if err != nil {
		return
	}
	s.liveSyncMu.Lock()
	if hasActive {
		if s.liveSyncActiveBots == nil {
			s.liveSyncActiveBots = make(map[string]bool, len(batch.ActiveStates))
		} else {
			clear(s.liveSyncActiveBots)
		}
		for _, st := range batch.ActiveStates {
			s.liveSyncActiveBots[st.BotID] = true
		}
		if ctx.Err() == nil && s.liveSyncHeartbeatTimer == nil {
			s.liveSyncHeartbeatTimer = time.AfterFunc(s.liveSyncHeartbeat(), s.onLiveSyncHeartbeat)
		}
	}
	_, dispatcher := s.ensureLiveSyncPrimitivesLocked()
	s.liveSyncMu.Unlock()

	log.Printf("[live-sync] peer=%s mesh connected; triggering reconcile", peerCfg.ID)
	dispatcher.ResetPeer(peerCfg.ID)
	dispatcher.Dispatch(peerCfg.ID, livePeerPayload{
		peer:  peerCfg,
		batch: batch,
		body:  body,
	})
}

func appendLiveSyncEvent(dst []liveSyncEvent, ev liveSyncEvent) []liveSyncEvent {
	if ev.Type == "secret_requests" || ev.Type == "questions" || ev.Type == "approvals" || ev.Type == "takeover" {
		for i := len(dst) - 1; i >= 0; i-- {
			if dst[i].Type == ev.Type {
				dst[i] = ev
				return dst
			}
		}
	}
	if ev.Type == "composer_prediction" && ev.BotID != "" {
		for i := len(dst) - 1; i >= 0; i-- {
			if dst[i].Type == ev.Type && dst[i].BotID == ev.BotID {
				dst[i] = ev
				return dst
			}
		}
	}
	if ev.Type == "bot_status" && ev.BotID != "" {
		nextActive := ev.active
		nextOK := ev.hasActive
		if !nextOK {
			var nextState hub.RemoteBotLiveState
			if json.Unmarshal(ev.Payload, &nextState) == nil {
				nextActive = nextState.IsActive()
				nextOK = true
				ev.active = nextActive
				ev.hasActive = true
			}
		}
		if nextOK {
			for i := len(dst) - 1; i >= 0; i-- {
				if dst[i].BotID != ev.BotID {
					continue
				}
				if dst[i].Type == "bot_status" {
					prevActive := dst[i].active
					prevOK := dst[i].hasActive
					if !prevOK {
						var prev hub.RemoteBotLiveState
						if json.Unmarshal(dst[i].Payload, &prev) == nil {
							prevActive = prev.IsActive()
							prevOK = true
							dst[i].active = prevActive
							dst[i].hasActive = true
						}
					}
					if prevOK && prevActive == nextActive {
						dst[i] = ev
						return dst
					}
				}
				break
			}
		}
	}
	if len(dst) >= liveSyncMaxQueuedEvents {
		dropIdx := -1
		for i, q := range dst {
			if q.Type == "turn_chunk" || q.Type == "task_chunk" {
				dropIdx = i
				break
			}
		}
		if dropIdx < 0 {
			dropIdx = 0
		}
		copy(dst[dropIdx:], dst[dropIdx+1:])
		dst[len(dst)-1] = liveSyncEvent{}
		dst = dst[:len(dst)-1]
		liveSyncDroppedChunks.Add(1)
	}
	return append(dst, ev)
}

func mergeLiveSyncPending(prev, next liveSyncPending) liveSyncPending {
	merged := liveSyncPending{
		events:    prev.events,
		reconcile: prev.reconcile || next.reconcile,
	}
	for _, ev := range next.events {
		merged.events = appendLiveSyncEvent(merged.events, ev)
	}
	return merged
}

func mergeLivePeerPayload(prev, next livePeerPayload) livePeerPayload {
	mergedEvents := prev.batch.Events
	for _, ev := range next.batch.Events {
		mergedEvents = appendLiveSyncEvent(mergedEvents, ev)
	}
	batch := next.batch
	batch.Events = mergedEvents
	if prev.batch.Reconcile && !next.batch.Reconcile {
		batch.Reconcile = true
		batch.ActiveStates = prev.batch.ActiveStates
		batch.ActiveTasks = prev.batch.ActiveTasks
		batch.ActiveSecrets = prev.batch.ActiveSecrets
		batch.ActiveQuestions = prev.batch.ActiveQuestions
		batch.ActiveApprovals = prev.batch.ActiveApprovals
		batch.ActiveTakeovers = prev.batch.ActiveTakeovers
	}
	return livePeerPayload{
		peer:  next.peer,
		batch: batch,
		body:  nil, // re-marshal merged batch on deliver
	}
}

func (s *HTTPServer) ensureLiveSyncPrimitivesLocked() (*coalesce.LeadingCoalescer[liveSyncPending], *coalesce.PeerDispatcher[string, livePeerPayload]) {
	if s.liveSyncDispatcher == nil {
		s.liveSyncDispatcher = coalesce.NewPeerDispatcher(coalesce.PeerDispatcherConfig[string, livePeerPayload]{
			Deliver:          s.deliverLivePeerPayload,
			Merge:            mergeLivePeerPayload,
			SendTimeout:      liveSyncPushTimeout,
			FailureThreshold: liveSyncFailureThreshold,
			BaseCooldown:     liveSyncPeerBaseCooldown,
			MaxCooldown:      liveSyncPeerMaxCooldown,
		})
	}
	if s.liveSyncCoalescer == nil {
		s.liveSyncCoalescer = coalesce.NewLeadingCoalescer(
			s.liveSyncDebounce(),
			mergeLiveSyncPending,
			s.emitLiveSyncPending,
		)
	}
	return s.liveSyncCoalescer, s.liveSyncDispatcher
}

func (s *HTTPServer) resetSyncPeerDispatchers(peerID string) {
	if s == nil || strings.TrimSpace(peerID) == "" {
		return
	}
	s.liveSyncMu.Lock()
	ld := s.liveSyncDispatcher
	s.liveSyncMu.Unlock()
	if ld != nil {
		ld.ResetPeer(peerID)
	}
	s.fastSyncMu.Lock()
	fd := s.fastSyncDispatcher
	s.fastSyncMu.Unlock()
	if fd != nil {
		fd.ResetPeer(peerID)
	}
}

func (s *HTTPServer) stopLivePeerSync() {
	s.stopLivePeerSyncContext(context.Background())
}

func (s *HTTPServer) stopLivePeerSyncContext(ctx context.Context) {
	if s == nil {
		return
	}
	s.liveSyncMu.Lock()
	if s.liveSyncHeartbeatTimer != nil {
		s.liveSyncHeartbeatTimer.Stop()
		s.liveSyncHeartbeatTimer = nil
	}
	c := s.liveSyncCoalescer
	d := s.liveSyncDispatcher
	s.liveSyncCoalescer = nil
	s.liveSyncDispatcher = nil
	s.liveSyncActiveBots = nil
	s.liveSyncPeerBackoff = nil
	s.liveSyncOfflinePeers = nil
	s.liveSyncMeshIDCache = nil
	s.liveSyncMu.Unlock()

	if c != nil {
		_ = c.CloseContext(ctx)
	}
	if d != nil {
		_ = d.CloseContext(ctx)
	}
}

func (s *HTTPServer) enqueueLiveSyncEvent(evt hub.Event) {
	if s == nil || s.hub == nil || !hub.IsCrossNodeLiveEvent(evt.Type) {
		return
	}
	enabled, _ := s.hub.SyncAutoConfig()
	if !enabled {
		return
	}
	peers := s.liveSyncPeerHosts()
	if len(peers) == 0 || !s.hasOnlineLiveSyncPeer(peers) {
		return
	}
	ctx := s.serverBaseContext()
	if ctx.Err() != nil {
		return
	}

	var (
		ev           liveSyncEvent
		isBotStatus  bool
		botActive    bool
		botID        = strings.TrimSpace(evt.BotID)
		scheduleBeat bool
	)

	if evt.Type == "bot_status" {
		var st hub.BotStatus
		switch p := evt.Payload.(type) {
		case hub.BotStatus:
			st = p
		case *hub.BotStatus:
			if p == nil {
				return
			}
			st = *p
		default:
			return
		}
		if botID == "" {
			botID = strings.TrimSpace(st.ID)
		}
		if botID == "" {
			return
		}
		liveState := hub.RemoteBotLiveStateFromStatus(s.selfHostID(), st, time.Now().UnixMilli())
		isBotStatus = true
		botActive = liveState.IsActive()
		if !botActive {
			s.liveSyncMu.Lock()
			wasActive := s.liveSyncActiveBots[botID]
			s.liveSyncMu.Unlock()
			if !wasActive {
				return
			}
		}
		raw, err := json.Marshal(liveState)
		if err != nil {
			return
		}
		ev = liveSyncEvent{Type: "bot_status", BotID: botID, Payload: raw, hasActive: true, active: botActive}
	} else if evt.Type == "message" || evt.Type == "message_updated" {
		var msg state.ChatMessage
		switch p := evt.Payload.(type) {
		case state.ChatMessage:
			msg = p
		case *state.ChatMessage:
			if p == nil {
				return
			}
			msg = *p
		default:
			return
		}
		if strings.TrimSpace(msg.ID) == "" || strings.TrimSpace(msg.BotID) == "" || msg.Role == "internal" {
			return
		}
		selfHost := strings.TrimSpace(s.selfHostID())
		if origin := strings.TrimSpace(msg.OriginHost); origin != "" && selfHost != "" && !strings.EqualFold(origin, selfHost) {
			return
		}
		raw, err := json.Marshal(msg)
		if err != nil || len(raw) > liveSyncMaxInlineMessageBytes {
			return
		}
		if botID == "" {
			botID = strings.TrimSpace(msg.BotID)
		}
		ev = liveSyncEvent{Type: evt.Type, BotID: botID, Payload: raw}
	} else {
		raw, err := hub.MarshalEventPayloadJSON(evt.Payload)
		if err != nil {
			return
		}
		ev = liveSyncEvent{Type: evt.Type, BotID: botID, Payload: raw}
		switch evt.Type {
		case "tool_use", "turn_chunk", "turn_plan", "turn_retry", "task_created", "task_updated":
			scheduleBeat = true
		case "secret_requests":
			switch p := evt.Payload.(type) {
			case hub.SecretRequestsPayload:
				scheduleBeat = len(p.Items) > 0
			case *hub.SecretRequestsPayload:
				scheduleBeat = p != nil && len(p.Items) > 0
			case map[string]any:
				if items, ok := p["items"].([]hub.PendingSecretRequest); ok && len(items) > 0 {
					scheduleBeat = true
				}
			}
		case "questions":
			switch p := evt.Payload.(type) {
			case hub.QuestionsPayload:
				scheduleBeat = len(p.Items) > 0
			case *hub.QuestionsPayload:
				scheduleBeat = p != nil && len(p.Items) > 0
			case map[string]any:
				if items, ok := p["items"].([]hub.PendingQuestion); ok && len(items) > 0 {
					scheduleBeat = true
				}
			}
		case "approvals":
			switch p := evt.Payload.(type) {
			case hub.ApprovalsPayload:
				scheduleBeat = len(p.Items) > 0
			case *hub.ApprovalsPayload:
				scheduleBeat = p != nil && len(p.Items) > 0
			case map[string]any:
				if items, ok := p["items"].([]hub.PendingApproval); ok && len(items) > 0 {
					scheduleBeat = true
				}
			}
		case "takeover":
			switch p := evt.Payload.(type) {
			case hub.TakeoverPayload:
				scheduleBeat = len(p.Items) > 0
			case *hub.TakeoverPayload:
				scheduleBeat = p != nil && len(p.Items) > 0
			case map[string]any:
				if items, ok := p["items"].([]desktop.TakeoverRequest); ok && len(items) > 0 {
					scheduleBeat = true
				}
			}
		}
	}

	s.liveSyncMu.Lock()
	if isBotStatus {
		if s.liveSyncActiveBots == nil {
			s.liveSyncActiveBots = make(map[string]bool)
		}
		wasActive := s.liveSyncActiveBots[botID]
		if !botActive && !wasActive {
			s.liveSyncMu.Unlock()
			return
		}
		if botActive {
			s.liveSyncActiveBots[botID] = true
			scheduleBeat = true
		} else {
			delete(s.liveSyncActiveBots, botID)
		}
	} else if evt.Type == "tool_use" || evt.Type == "turn_chunk" || evt.Type == "turn_plan" || evt.Type == "turn_retry" {
		if botID != "" {
			if s.liveSyncActiveBots == nil {
				s.liveSyncActiveBots = make(map[string]bool)
			}
			s.liveSyncActiveBots[botID] = true
		}
	}

	if scheduleBeat && s.liveSyncHeartbeatTimer == nil {
		s.liveSyncHeartbeatTimer = time.AfterFunc(s.liveSyncHeartbeat(), s.onLiveSyncHeartbeat)
	}
	c, _ := s.ensureLiveSyncPrimitivesLocked()
	s.liveSyncMu.Unlock()

	c.Push(liveSyncPending{events: []liveSyncEvent{ev}})
}

func (s *HTTPServer) onLiveSyncHeartbeat() {
	if s == nil || s.hub == nil {
		return
	}
	ctx := s.serverBaseContext()
	if ctx.Err() != nil {
		return
	}
	s.liveSyncMu.Lock()
	s.liveSyncHeartbeatTimer = nil
	c, _ := s.ensureLiveSyncPrimitivesLocked()
	s.liveSyncMu.Unlock()

	c.Push(liveSyncPending{reconcile: true})
}

func (s *HTTPServer) emitLiveSyncPending(p liveSyncPending) {
	if s == nil || s.hub == nil {
		return
	}
	ctx := s.serverBaseContext()
	if ctx.Err() != nil || (len(p.events) == 0 && !p.reconcile) {
		return
	}

	peers := s.liveSyncPeerHosts()
	if len(peers) == 0 || !s.hasOnlineLiveSyncPeer(peers) {
		return
	}

	var batch liveSyncBatch
	if p.reconcile {
		var hasActive bool
		batch, hasActive = s.buildLiveSyncReconcileBatch(p.events)

		s.liveSyncMu.Lock()
		if hasActive {
			if s.liveSyncActiveBots == nil {
				s.liveSyncActiveBots = make(map[string]bool, len(batch.ActiveStates))
			} else {
				clear(s.liveSyncActiveBots)
			}
			for _, st := range batch.ActiveStates {
				s.liveSyncActiveBots[st.BotID] = true
			}
			if ctx.Err() == nil && s.liveSyncHeartbeatTimer == nil {
				s.liveSyncHeartbeatTimer = time.AfterFunc(s.liveSyncHeartbeat(), s.onLiveSyncHeartbeat)
			}
		} else {
			clear(s.liveSyncActiveBots)
		}
		s.liveSyncMu.Unlock()
	} else {
		batch = liveSyncBatch{
			OriginHost: s.selfHostID(),
			SentAt:     time.Now().UnixMilli(),
			Events:     p.events,
		}
	}

	s.pushLiveSyncBatch(ctx, batch)
}

func (s *HTTPServer) pushLiveSyncBatch(ctx context.Context, batch liveSyncBatch) {
	if s == nil || s.hub == nil || ctx.Err() != nil {
		return
	}
	enabled, _ := s.hub.SyncAutoConfig()
	if !enabled {
		return
	}
	peers := s.liveSyncPeerHosts()
	if len(peers) == 0 {
		return
	}

	incompatible := s.incompatiblePeerIDs(peers)

	now := time.Now()
	var eligibleBuf [8]config.SyncPeerConfig
	eligible := eligibleBuf[:0]
	for _, p := range peers {
		if ctx.Err() != nil {
			break
		}
		if incompatible[p.ID] {
			continue
		}
		if isMesh, connected := s.liveSyncMeshPeerState(p); isMesh && !connected {
			s.noteLiveSyncPeerOffline(p.ID)
			continue
		}
		eligible = append(eligible, p)
	}
	if !batch.Reconcile && len(eligible) > 0 {
		eligible = s.filterUnbackedOffLiveSyncPeers(eligible, now)
	}
	if len(eligible) == 0 {
		return
	}

	body, err := json.Marshal(batch)
	if err != nil {
		return
	}

	s.liveSyncMu.Lock()
	_, dispatcher := s.ensureLiveSyncPrimitivesLocked()
	s.liveSyncMu.Unlock()

	for _, p := range eligible {
		if ctx.Err() != nil {
			break
		}
		if batch.Reconcile {
			dispatcher.ResetPeer(p.ID)
		}
		dispatcher.Dispatch(p.ID, livePeerPayload{
			peer:  p,
			batch: batch,
			body:  body,
		})
	}
}

func (s *HTTPServer) filterUnbackedOffLiveSyncPeers(peers []config.SyncPeerConfig, now time.Time) []config.SyncPeerConfig {
	if len(peers) == 0 {
		return peers
	}
	s.liveSyncMu.Lock()
	if len(s.liveSyncPeerBackoff) == 0 {
		s.liveSyncMu.Unlock()
		return peers
	}
	out := peers[:0]
	for _, p := range peers {
		until := s.liveSyncPeerBackoff[p.ID]
		if !until.IsZero() && now.Before(until) {
			continue
		}
		out = append(out, p)
	}
	s.liveSyncMu.Unlock()
	return out
}

func (s *HTTPServer) isLiveSyncPeerBackedOff(peerID string, now time.Time) bool {
	s.liveSyncMu.Lock()
	until := s.liveSyncPeerBackoff[peerID]
	s.liveSyncMu.Unlock()
	return !until.IsZero() && now.Before(until)
}

func (s *HTTPServer) markLiveSyncPeerFailed(peerID string) {
	s.liveSyncMu.Lock()
	if s.liveSyncPeerBackoff == nil {
		s.liveSyncPeerBackoff = make(map[string]time.Time)
	}
	s.liveSyncPeerBackoff[peerID] = time.Now().Add(liveSyncPeerBaseCooldown)
	s.liveSyncMu.Unlock()
}

func (s *HTTPServer) clearLiveSyncPeerBackoff(peerID string) {
	s.liveSyncMu.Lock()
	delete(s.liveSyncPeerBackoff, peerID)
	s.liveSyncMu.Unlock()
}

func (s *HTTPServer) deliverLivePeerPayload(pctx context.Context, _ string, payload livePeerPayload) error {
	if s == nil || s.hub == nil {
		return nil
	}
	if s.serverBaseContext().Err() != nil {
		return context.Canceled
	}
	peer := payload.peer
	if isMesh, connected := s.liveSyncMeshPeerState(peer); isMesh && !connected {
		s.noteLiveSyncPeerOffline(peer.ID)
		return nil
	}
	if !payload.batch.Reconcile {
		s.liveSyncMu.Lock()
		needsReconcile := s.liveSyncNeedsReconcile[peer.ID]
		s.liveSyncMu.Unlock()
		if needsReconcile {
			payload.batch.Reconcile = true
			payload.batch.ActiveStates = s.hub.SnapshotActiveLocalLiveStates()
			payload.batch.ActiveTasks = s.hub.SnapshotActiveLocalLiveTasks()
			payload.batch.ActiveSecrets = s.hub.SnapshotActiveLocalSecrets()
			payload.batch.ActiveQuestions = s.hub.SnapshotActiveLocalQuestions()
			payload.batch.ActiveApprovals = s.hub.SnapshotActiveLocalApprovals()
			payload.batch.ActiveTakeovers = s.hub.SnapshotActiveLocalTakeovers()
			payload.body = nil
		}
	}
	body := payload.body
	if len(body) == 0 {
		var err error
		body, err = json.Marshal(payload.batch)
		if err != nil {
			log.Printf("[live-sync] marshal batch failed peer=%s: %v", peer.ID, err)
			return nil
		}
	}
	cli, base, tok, cleanup, err := s.dialPeerHTTP(pctx, peer, liveSyncPushTimeout)
	if err != nil {
		return err
	}
	defer cleanup()
	req, err := http.NewRequestWithContext(pctx, http.MethodPost, base+"/api/sync/live", bytes.NewReader(body))
	if err != nil {
		return nil
	}
	req.Header.Set("Content-Type", "application/json")
	if tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	setPeerProtocolHeaders(req.Header)
	resp, err := cli.Do(req)
	if err != nil {
		return err
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()
	if isUpstreamAuthStatus(resp.StatusCode) {
		log.Printf("[live-sync] auth rejected peer=%s status=%d; keeping backoff", peer.ID, resp.StatusCode)
		s.markLiveSyncPeerFailed(peer.ID)
		return fmt.Errorf("live sync auth failed status %d", resp.StatusCode)
	}
	if resp.StatusCode >= 500 || resp.StatusCode == http.StatusNotFound {
		return fmt.Errorf("live sync status %d", resp.StatusCode)
	}
	s.clearLiveSyncPeerBackoff(peer.ID)
	s.liveSyncMu.Lock()
	delete(s.liveSyncOfflinePeers, peer.ID)
	if payload.batch.Reconcile {
		delete(s.liveSyncNeedsReconcile, peer.ID)
	}
	s.liveSyncMu.Unlock()
	return nil
}

func (s *HTTPServer) ensureRemoteLiveReaper() {
	if s == nil || s.hub == nil {
		return
	}
	ctx := s.serverBaseContext()
	if ctx.Err() != nil {
		return
	}
	s.liveSyncMu.Lock()
	if s.liveReaperRunning {
		s.liveSyncMu.Unlock()
		return
	}
	s.liveReaperRunning = true
	s.bgWG.Add(1)
	interval := s.liveSyncReapInterval()
	s.liveSyncMu.Unlock()

	go func() {
		defer func() {
			s.liveSyncMu.Lock()
			s.liveReaperRunning = false
			s.liveSyncMu.Unlock()
			s.bgWG.Done()
		}()
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if s.hub == nil {
					return
				}
				s.hub.ReapExpiredRemoteLiveStates()
				if !s.hub.HasRemoteLiveStates() {
					return
				}
			}
		}
	}()
}

var (
	syncLiveOKJSON      = []byte("{\"ok\":true}\n")
	syncLivePostBufPool = sync.Pool{
		New: func() any { return bytes.NewBuffer(make([]byte, 0, 2048)) },
	}
)

func (s *HTTPServer) handleSyncLivePost(w http.ResponseWriter, r *http.Request) {
	if !s.enforcePeerSyncVersion(w, r) {
		return
	}
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	buf := syncLivePostBufPool.Get().(*bytes.Buffer)
	buf.Reset()
	defer func() {
		if buf.Cap() <= 128<<10 {
			buf.Reset()
			syncLivePostBufPool.Put(buf)
		}
	}()
	clearDeadline := setBodyReadDeadline(w, syncLiveBodyTimeout)
	_, readErr := buf.ReadFrom(http.MaxBytesReader(w, r.Body, 2<<20))
	if readErr != nil {
		w.Header().Set("Connection", "close")
		if isReadTimeoutErr(readErr) {
			writeJSON(w, http.StatusRequestTimeout, map[string]any{"error": "live sync body read timeout"})
			return
		}
		clearDeadline()
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid live sync json"})
		return
	}
	clearDeadline()
	var batch liveSyncBatch
	if err := json.Unmarshal(buf.Bytes(), &batch); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid live sync json"})
		return
	}
	origin := strings.TrimSpace(batch.OriginHost)
	if origin == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "originHost is required"})
		return
	}
	if !strings.EqualFold(origin, s.selfHostID()) {
		if batch.Reconcile {
			s.hub.ReconcileRemoteLiveHost(origin, batch.ActiveStates, batch.ActiveTasks)
			s.hub.ApplyRemoteSecrets(origin, batch.ActiveSecrets)
			s.hub.ApplyRemoteQuestions(origin, batch.ActiveQuestions)
			s.hub.ApplyRemoteApprovals(origin, batch.ActiveApprovals)
			s.hub.ApplyRemoteTakeovers(origin, batch.ActiveTakeovers)
		}
		for _, ev := range batch.Events {
			if ev.Type == "message" || ev.Type == "message_updated" {
				s.applyRemoteLiveMessage(origin, ev.Payload)
				continue
			}
			s.hub.ApplyRemoteLiveEvent(origin, ev.Type, ev.BotID, ev.Payload)
		}
		if s.hub.HasRemoteLiveStates() {
			s.ensureRemoteLiveReaper()
		}
	}
	h := w.Header()
	h.Set("Content-Type", "application/json; charset=utf-8")
	h.Set("Content-Length", "12")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(syncLiveOKJSON)
}

func (s *HTTPServer) applyRemoteLiveMessage(origin string, rawPayload json.RawMessage) {
	if s == nil || s.hub == nil || len(rawPayload) == 0 {
		return
	}
	store := s.hub.Store()
	if store == nil {
		return
	}
	var msg state.ChatMessage
	if err := json.Unmarshal(rawPayload, &msg); err != nil {
		return
	}
	msg.ID = strings.TrimSpace(msg.ID)
	msg.BotID = strings.TrimSpace(msg.BotID)
	if msg.ID == "" || msg.BotID == "" || msg.Role == "internal" {
		return
	}
	if strings.TrimSpace(msg.OriginHost) == "" {
		msg.OriginHost = origin
	}
	if strings.EqualFold(strings.TrimSpace(msg.OriginHost), strings.TrimSpace(s.selfHostID())) {
		return
	}
	impRes, err := store.ImportMessagesDetailed([]state.SyncMessageRow{state.ChatMessageToSyncRow(msg)})
	if err != nil {
		return
	}
	if impRes.Affected > 0 {
		s.hub.InvalidateBotStatusCache(msg.BotID)
		s.broadcastSyncedMessages(impRes.Inserted, impRes.Updated, impRes.TouchedBots, impRes.Affected)
	} else if msg.Role == "assistant" {
		s.hub.ClearRemoteLiveBotForSyncedMessage(msg)
	}
}
