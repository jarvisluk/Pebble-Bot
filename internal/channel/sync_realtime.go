package channel

import (
	"bot-hub/internal/cluster"
	"bot-hub/internal/config"
	"bot-hub/internal/eventlog"
	"bot-hub/internal/mesh"
	"bot-hub/internal/state"
	"bot-hub/internal/tunnel"
	"context"
	"strings"
	"sync"
	"time"
)

const (
	defaultFastPeerSyncDebounce = 15 * time.Millisecond
	fastPeerSyncTimeout         = 5 * time.Second
	fastPeerSyncMaxConcurrency  = 8
	inlineSyncedMsgLimit        = 20
)

func (s *HTTPServer) broadcastSyncedMessages(inserted, updated []state.ChatMessage, touchedBots []string, totalAffected int) bool {
	if s == nil || s.hub == nil || totalAffected <= 0 {
		return false
	}
	if len(inserted)+len(updated) > 0 && totalAffected <= inlineSyncedMsgLimit && len(inserted)+len(updated) <= inlineSyncedMsgLimit {
		for _, m := range inserted {
			if m.ID == "" || m.BotID == "" || m.Role == "internal" {
				continue
			}
			s.hub.BroadcastLocalSSE("message", m.BotID, m)
		}
		for _, m := range updated {
			if m.ID == "" || m.BotID == "" || m.Role == "internal" {
				continue
			}
			s.hub.BroadcastLocalSSE("message_updated", m.BotID, m)
		}
		return true
	}
	payload := map[string]any{"messagesSynced": totalAffected, "filesSynced": 0, "conflicts": 0}
	if len(touchedBots) > 0 {
		payload["botIds"] = touchedBots
	}
	s.hub.BroadcastLocalSSE("sync_merged", "", payload)
	return true
}
func (s *HTTPServer) stopFastPeerSync() {
	if s == nil {
		return
	}
	s.fastSyncMu.Lock()
	if s.fastSyncTimer != nil {
		s.fastSyncTimer.Stop()
		s.fastSyncTimer = nil
	}
	s.fastSyncPortable = false
	s.fastSyncMessages = false
	s.fastSyncEventLog = false
	s.fastSyncFiles = false
	s.fastSyncMsgUIDs = nil
	s.fastSyncMu.Unlock()
}
func (s *HTTPServer) invalidateManifestAndTriggerFileSync() {
	if s == nil {
		return
	}
	s.scheduleFastPeerSync("files", "")
}
func (s *HTTPServer) scheduleFastPeerSync(kind, msgID string) {
	if s == nil || s.hub == nil {
		return
	}
	if kind == "files" {
		s.syncService().InvalidateManifestCache()
	}
	if enabled, _ := s.hub.SyncAutoConfig(); !enabled || len(s.configuredPeerHosts()) == 0 {
		return
	}
	if ctx := s.serverBaseContext(); ctx.Err() != nil {
		return
	}
	s.fastSyncMu.Lock()
	switch kind {
	case "portable":
		s.fastSyncPortable = true
	case "eventlog":
		s.fastSyncEventLog = true
	case "files":
		s.fastSyncFiles = true
	case "messages":
		if s.fastSyncMessages = true; msgID != "" {
			if s.fastSyncMsgUIDs == nil {
				s.fastSyncMsgUIDs = make(map[string]struct{})
			}
			if len(s.fastSyncMsgUIDs) < 64 {
				s.fastSyncMsgUIDs[msgID] = struct{}{}
			}
		}
	default:
		s.fastSyncMu.Unlock()
		return
	}
	if s.fastSyncRunning || s.fastSyncTimer != nil {
		s.fastSyncMu.Unlock()
		return
	}
	debounce := s.fastSyncDebounceOverride
	if debounce <= 0 {
		debounce = defaultFastPeerSyncDebounce
	}
	s.fastSyncTimer = time.AfterFunc(debounce, func() {
		s.startFastPeerSyncWorker()
	})
	s.fastSyncMu.Unlock()
}
func (s *HTTPServer) startFastPeerSyncWorker() {
	if s == nil {
		return
	}
	ctx := s.serverBaseContext()
	s.fastSyncMu.Lock()
	if s.fastSyncTimer = nil; ctx.Err() != nil || s.fastSyncRunning || (!s.fastSyncPortable && !s.fastSyncMessages && !s.fastSyncEventLog && !s.fastSyncFiles) {
		s.fastSyncMu.Unlock()
		return
	}
	s.fastSyncRunning = true
	s.bgWG.Add(1)
	s.fastSyncMu.Unlock()
	go func() {
		defer func() {
			s.fastSyncMu.Lock()
			s.fastSyncRunning = false
			if hasMore := ctx.Err() == nil && (s.fastSyncPortable || s.fastSyncMessages || s.fastSyncEventLog || s.fastSyncFiles); hasMore && s.fastSyncTimer == nil {
				debounce := s.fastSyncDebounceOverride
				if debounce <= 0 {
					debounce = defaultFastPeerSyncDebounce
				}
				s.fastSyncTimer = time.AfterFunc(debounce, func() {
					s.startFastPeerSyncWorker()
				})
			}
			s.fastSyncMu.Unlock()
			s.bgWG.Done()
		}()
		for {
			if ctx.Err() != nil {
				return
			}
			s.fastSyncMu.Lock()
			doPortable := s.fastSyncPortable
			doMessages := s.fastSyncMessages
			doEventLog := s.fastSyncEventLog
			doFiles := s.fastSyncFiles
			var msgUIDs []string
			if len(s.fastSyncMsgUIDs) > 0 {
				msgUIDs = make([]string, 0, len(s.fastSyncMsgUIDs))
				for uid := range s.fastSyncMsgUIDs {
					msgUIDs = append(msgUIDs, uid)
				}
			}
			s.fastSyncPortable = false
			s.fastSyncMessages = false
			s.fastSyncEventLog = false
			s.fastSyncFiles = false
			s.fastSyncMsgUIDs = nil
			s.fastSyncMu.Unlock()
			if !doPortable && !doMessages && !doEventLog && !doFiles {
				return
			}
			s.runFastPeerSyncBatch(ctx, doPortable, doMessages, doEventLog, doFiles, msgUIDs)
		}
	}()
}
func (s *HTTPServer) runFastPeerSyncBatch(ctx context.Context, doPortable, doMessages, doEventLog, doFiles bool, msgUIDs []string) {
	if s == nil || s.hub == nil || ctx.Err() != nil {
		return
	}
	if enabled, _ := s.hub.SyncAutoConfig(); !enabled {
		return
	}
	peers := s.configuredPeerHosts()
	if len(peers) == 0 {
		return
	}
	s.fleetObsMu.Lock()
	obsSnap := make(map[string]cluster.PeerObservation, len(s.fleetPeerObs))
	for k, v := range s.fleetPeerObs {
		obsSnap[k] = v
	}
	s.fleetObsMu.Unlock()
	svc := s.syncService()
	sem := make(chan struct{}, fastPeerSyncMaxConcurrency)
	var wg sync.WaitGroup
	for _, p := range peers {
		if ctx.Err() != nil {
			break
		}
		if obs, ok := obsSnap[p.ID]; ok && obs.Incompatible {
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
			pctx, cancel := context.WithTimeout(ctx, fastPeerSyncTimeout)
			defer cancel()
			meshSynced := false
			if (doMessages || doEventLog) && s.hub.MeshSync() != nil {
				if pid, ok := s.resolveKnownPeerMeshID(peer); ok {
					if _, err := s.syncPeerViaMesh(pctx, peer.ID, pid); err == nil {
						meshSynced = true
					}
				}
			}
			if needHTTP := doPortable || doFiles || (doMessages && !meshSynced); !needHTTP {
				return
			}
			cli, base, tok, cleanup, err := s.dialPeerHTTP(pctx, peer, fastPeerSyncTimeout)
			if err != nil {
				return
			}
			defer cleanup()
			if doFiles {
				_, _ = svc.PushToPeer(pctx, cli, base, tok)
				return
			}
			if doPortable {
				_, _ = svc.PushPortableToPeer(pctx, cli, base, tok)
			}
			if doMessages && !meshSynced {
				_, _ = svc.PushDeltaToPeer(pctx, cli, base, tok, peer.ID, msgUIDs)
			}
		}()
	}
	wg.Wait()
}
func (s *HTTPServer) onPassiveMeshEventSync(peer mesh.PeerID, stats eventlog.ReconcileStats) {
	if s == nil || s.hub == nil || stats.Received <= 0 {
		return
	}
	s.peerMeshMu.Lock()
	active := s.activeMeshSync[peer] > 0
	s.peerMeshMu.Unlock()
	if active {
		return
	}
	ctx := s.serverBaseContext()
	if ctx.Err() != nil {
		return
	}
	s.bgWG.Add(1)
	go func() {
		defer s.bgWG.Done()
		rctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		_, _ = s.replayMeshEventLog(rctx, peer, stats)
	}()
}
func (s *HTTPServer) resolveKnownPeerMeshID(p config.SyncPeerConfig) (mesh.PeerID, bool) {
	if s == nil {
		return mesh.ZeroPeerID, false
	}
	cleanURL, _ := tunnel.ExtractTokenFromLink(strings.TrimSpace(p.URL))
	if cleanURL = strings.TrimRight(strings.TrimSpace(cleanURL), "/"); strings.HasPrefix(strings.ToLower(cleanURL), "mesh://") {
		if parsed, err := tunnel.ParseMeshLinkFull(cleanURL); err == nil && parsed.Peer != nil && !parsed.Peer.IsZero() {
			if s.hub != nil {
				if mn := s.hub.MeshNode(); mn != nil {
					if allAddrs := parsed.AllAddrs(); len(allAddrs) > 0 {
						mn.AddPeerHint(*parsed.Peer, allAddrs...)
					}
					if parsed.TailcatAddr != "" {
						mn.AddPeerUnderlay(*parsed.Peer, tunnel.TailcatUnderlayKind, parsed.TailcatAddr)
					}
				}
			}
			return *parsed.Peer, true
		}
	}
	if key := strings.ToLower(strings.TrimSpace(p.ID)); key != "" {
		s.peerMeshMu.Lock()
		ep, ok := s.peerMeshEndpoints[key]
		s.peerMeshMu.Unlock()
		if ok && !ep.PeerID.IsZero() {
			return ep.PeerID, true
		}
		if s.hub != nil {
			if pid, ok := s.hub.ResolveDeviceMeshPeer(key); ok && !pid.IsZero() {
				return pid, true
			}
		}
	}
	return mesh.ZeroPeerID, false
}
func (s *HTTPServer) triggerPeerReconnectSync(peer config.SyncPeerConfig) {
	if s == nil || s.hub == nil || strings.TrimSpace(peer.ID) == "" {
		return
	}
	if enabled, _ := s.hub.SyncAutoConfig(); !enabled {
		return
	}
	ctx := s.serverBaseContext()
	if ctx.Err() != nil {
		return
	}
	key := strings.ToLower(strings.TrimSpace(peer.ID))
	s.reconnectSyncMu.Lock()
	if s.reconnectSyncInFlight == nil {
		s.reconnectSyncInFlight = make(map[string]bool)
	}
	if s.reconnectSyncInFlight[key] {
		s.reconnectSyncMu.Unlock()
		return
	}
	s.reconnectSyncInFlight[key] = true
	s.bgWG.Add(1)
	s.reconnectSyncMu.Unlock()
	go func() {
		defer func() {
			s.reconnectSyncMu.Lock()
			delete(s.reconnectSyncInFlight, key)
			s.reconnectSyncMu.Unlock()
			s.bgWG.Done()
		}()
		pctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		if s.hub.MeshSync() != nil {
			if pid, ok := s.resolveKnownPeerMeshID(peer); ok {
				_, _ = s.syncPeerViaMesh(pctx, peer.ID, pid)
			}
		}
		cli, base, tok, cleanup, err := s.dialPeerHTTP(pctx, peer, 10*time.Second)
		if err != nil {
			return
		}
		defer cleanup()
		svc := s.syncService()
		_, _ = svc.PushPortableToPeer(pctx, cli, base, tok)
		_, _ = svc.PullFromPeer(pctx, cli, base, tok)
	}()
}
