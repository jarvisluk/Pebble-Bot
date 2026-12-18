package channel

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"bot-hub/internal/cluster"
	"bot-hub/internal/hub"
	"bot-hub/internal/protocol"
	"bot-hub/internal/state"
)

const (
	defaultLiveSyncDebounce     = 25 * time.Millisecond
	defaultLiveSyncHeartbeat    = 5 * time.Second
	defaultLiveSyncReapInterval = 3 * time.Second
	liveSyncPushTimeout         = 2500 * time.Millisecond
	liveSyncPeerFailCooldown    = 5 * time.Second
	liveSyncMaxQueuedEvents     = 128
	liveSyncMaxConcurrency      = 8
)

type liveSyncEvent struct {
	Type    string          `json:"type"`
	BotID   string          `json:"botId,omitempty"`
	Payload json.RawMessage `json:"payload"`
}

type liveSyncBatch struct {
	OriginHost   string                   `json:"originHost"`
	SentAt       int64                    `json:"sentAt"`
	Events       []liveSyncEvent          `json:"events,omitempty"`
	ActiveStates []hub.RemoteBotLiveState `json:"activeStates,omitempty"`
	ActiveTasks  []state.BotTask          `json:"activeTasks,omitempty"`
	Reconcile    bool                     `json:"reconcile,omitempty"`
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

func (s *HTTPServer) stopLivePeerSync() {
	if s == nil {
		return
	}
	s.liveSyncMu.Lock()
	if s.liveSyncTimer != nil {
		s.liveSyncTimer.Stop()
		s.liveSyncTimer = nil
	}
	if s.liveSyncHeartbeatTimer != nil {
		s.liveSyncHeartbeatTimer.Stop()
		s.liveSyncHeartbeatTimer = nil
	}
	s.liveSyncQueue = nil
	s.liveSyncActiveBots = nil
	s.liveSyncNeedReconcile = false
	s.liveSyncPeerBackoff = nil
	s.liveSyncMu.Unlock()
}

func (s *HTTPServer) enqueueLiveSyncEvent(evt hub.Event) {
	if s == nil || s.hub == nil || !hub.IsCrossNodeLiveEvent(evt.Type) {
		return
	}
	enabled, _ := s.hub.SyncAutoConfig()
	if !enabled || len(s.configuredPeerHosts()) == 0 {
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
		raw, err := json.Marshal(liveState)
		if err != nil {
			return
		}
		ev = liveSyncEvent{Type: "bot_status", BotID: botID, Payload: raw}
	} else {
		raw, err := json.Marshal(evt.Payload)
		if err != nil {
			return
		}
		ev = liveSyncEvent{Type: evt.Type, BotID: botID, Payload: raw}
		if evt.Type == "tool_use" || evt.Type == "turn_chunk" || evt.Type == "turn_plan" || evt.Type == "task_created" || evt.Type == "task_updated" {
			scheduleBeat = true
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
	} else if evt.Type == "tool_use" || evt.Type == "turn_chunk" || evt.Type == "turn_plan" {
		if botID != "" {
			if s.liveSyncActiveBots == nil {
				s.liveSyncActiveBots = make(map[string]bool)
			}
			s.liveSyncActiveBots[botID] = true
		}
	}

	replaced := false
	if isBotStatus {
		for i := len(s.liveSyncQueue) - 1; i >= 0; i-- {
			if s.liveSyncQueue[i].BotID != botID {
				continue
			}
			if s.liveSyncQueue[i].Type == "bot_status" {
				var prev hub.RemoteBotLiveState
				if json.Unmarshal(s.liveSyncQueue[i].Payload, &prev) == nil && prev.IsActive() == botActive {
					s.liveSyncQueue[i] = ev
					replaced = true
				}
			}
			break
		}
	}
	if !replaced {
		if len(s.liveSyncQueue) >= liveSyncMaxQueuedEvents {
			dropIdx := -1
			for i, q := range s.liveSyncQueue {
				if q.Type == "turn_chunk" || q.Type == "task_chunk" {
					dropIdx = i
					break
				}
			}
			if dropIdx >= 0 {
				s.liveSyncQueue = append(s.liveSyncQueue[:dropIdx], s.liveSyncQueue[dropIdx+1:]...)
			} else {
				s.liveSyncQueue = s.liveSyncQueue[1:]
			}
		}
		s.liveSyncQueue = append(s.liveSyncQueue, ev)
	}

	if scheduleBeat && s.liveSyncHeartbeatTimer == nil {
		s.liveSyncHeartbeatTimer = time.AfterFunc(s.liveSyncHeartbeat(), s.onLiveSyncHeartbeat)
	}

	if !s.liveSyncRunning && s.liveSyncTimer == nil {
		s.liveSyncTimer = time.AfterFunc(s.liveSyncDebounce(), s.startLiveSyncWorker)
	}
	s.liveSyncMu.Unlock()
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
	s.liveSyncNeedReconcile = true
	if !s.liveSyncRunning && s.liveSyncTimer == nil {
		s.liveSyncTimer = time.AfterFunc(0, s.startLiveSyncWorker)
	}
	s.liveSyncMu.Unlock()
}

func (s *HTTPServer) startLiveSyncWorker() {
	if s == nil {
		return
	}
	ctx := s.serverBaseContext()
	s.liveSyncMu.Lock()
	s.liveSyncTimer = nil
	if ctx.Err() != nil || s.liveSyncRunning || (len(s.liveSyncQueue) == 0 && !s.liveSyncNeedReconcile) {
		s.liveSyncMu.Unlock()
		return
	}
	s.liveSyncRunning = true
	s.bgWG.Add(1)
	s.liveSyncMu.Unlock()

	go func() {
		defer func() {
			s.liveSyncMu.Lock()
			s.liveSyncRunning = false
			hasMore := ctx.Err() == nil && (len(s.liveSyncQueue) > 0 || s.liveSyncNeedReconcile)
			if hasMore && s.liveSyncTimer == nil {
				s.liveSyncTimer = time.AfterFunc(s.liveSyncDebounce(), s.startLiveSyncWorker)
			}
			s.liveSyncMu.Unlock()
			s.bgWG.Done()
		}()

		for {
			if ctx.Err() != nil {
				return
			}
			s.liveSyncMu.Lock()
			events := s.liveSyncQueue
			reconcile := s.liveSyncNeedReconcile
			s.liveSyncQueue = nil
			s.liveSyncNeedReconcile = false
			s.liveSyncMu.Unlock()

			if len(events) == 0 && !reconcile {
				return
			}

			batch := liveSyncBatch{
				OriginHost: s.selfHostID(),
				SentAt:     time.Now().UnixMilli(),
				Events:     events,
			}
			if reconcile && s.hub != nil {
				activeBots := s.hub.SnapshotActiveLocalLiveStates()
				activeTasks := s.hub.SnapshotActiveLocalLiveTasks()
				batch.Reconcile = true
				batch.ActiveStates = activeBots
				batch.ActiveTasks = activeTasks

				s.liveSyncMu.Lock()
				if len(activeBots) > 0 || len(activeTasks) > 0 {
					if s.liveSyncActiveBots == nil {
						s.liveSyncActiveBots = make(map[string]bool, len(activeBots))
					} else {
						clear(s.liveSyncActiveBots)
					}
					for _, st := range activeBots {
						s.liveSyncActiveBots[st.BotID] = true
					}
					if ctx.Err() == nil && s.liveSyncHeartbeatTimer == nil {
						s.liveSyncHeartbeatTimer = time.AfterFunc(s.liveSyncHeartbeat(), s.onLiveSyncHeartbeat)
					}
				} else {
					clear(s.liveSyncActiveBots)
				}
				s.liveSyncMu.Unlock()
			}

			s.pushLiveSyncBatch(ctx, batch)
		}
	}()
}

func (s *HTTPServer) pushLiveSyncBatch(ctx context.Context, batch liveSyncBatch) {
	if s == nil || s.hub == nil || ctx.Err() != nil {
		return
	}
	enabled, _ := s.hub.SyncAutoConfig()
	if !enabled {
		return
	}
	peers := s.configuredPeerHosts()
	if len(peers) == 0 {
		return
	}
	body, err := json.Marshal(batch)
	if err != nil {
		return
	}

	s.fleetObsMu.Lock()
	obsSnap := make(map[string]cluster.PeerObservation, len(s.fleetPeerObs))
	for k, v := range s.fleetPeerObs {
		obsSnap[k] = v
	}
	s.fleetObsMu.Unlock()

	now := time.Now()
	sem := make(chan struct{}, liveSyncMaxConcurrency)
	var wg sync.WaitGroup

	for _, p := range peers {
		if ctx.Err() != nil {
			break
		}
		if obs, ok := obsSnap[p.ID]; ok && obs.Incompatible {
			continue
		}
		if !batch.Reconcile && s.isLiveSyncPeerBackedOff(p.ID, now) {
			continue
		}
		peer := p
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer func() {
				<-sem
				wg.Done()
			}()
			pctx, cancel := context.WithTimeout(ctx, liveSyncPushTimeout)
			defer cancel()
			cli, base, tok, cleanup, err := s.dialPeerHTTP(pctx, peer, liveSyncPushTimeout)
			if err != nil {
				s.markLiveSyncPeerFailed(peer.ID)
				return
			}
			defer cleanup()
			req, err := http.NewRequestWithContext(pctx, http.MethodPost, base+"/api/sync/live", bytes.NewReader(body))
			if err != nil {
				return
			}
			req.Header.Set("Content-Type", "application/json")
			if tok != "" {
				req.Header.Set("Authorization", "Bearer "+tok)
			}
			if v := strings.TrimSpace(protocol.AppVersion); v != "" {
				req.Header.Set(protocol.HeaderVersion, v)
			}
			resp, err := cli.Do(req)
			if err != nil {
				s.markLiveSyncPeerFailed(peer.ID)
				return
			}
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			_ = resp.Body.Close()
			if resp.StatusCode >= 200 && resp.StatusCode < 300 {
				s.clearLiveSyncPeerBackoff(peer.ID)
			} else if resp.StatusCode >= 500 || resp.StatusCode == http.StatusNotFound {
				s.markLiveSyncPeerFailed(peer.ID)
			}
		}()
	}
	wg.Wait()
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
	s.liveSyncPeerBackoff[peerID] = time.Now().Add(liveSyncPeerFailCooldown)
	s.liveSyncMu.Unlock()
}

func (s *HTTPServer) clearLiveSyncPeerBackoff(peerID string) {
	s.liveSyncMu.Lock()
	delete(s.liveSyncPeerBackoff, peerID)
	s.liveSyncMu.Unlock()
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
		}
		for _, ev := range batch.Events {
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
