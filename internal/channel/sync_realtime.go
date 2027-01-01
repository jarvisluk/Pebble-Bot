package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/eventlog"
	"bot-hub/internal/state"
	"bot-hub/internal/syncer"
	"bot-hub/internal/tunnel"
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"sync"
	"time"

	"github.com/jarvisluk/pebble-kit/coalesce"
	"github.com/jarvisluk/pebble-kit/mesh"
)

const (
	defaultFastPeerSyncDebounce     = 6 * time.Millisecond
	defaultPortableTrailingCooldown = 2 * time.Millisecond
	fastPeerSyncTimeout             = 20 * time.Second
	fastPeerSyncFlushTimeout        = 1500 * time.Millisecond
	fastPeerSyncPostFlushTimeout    = 300 * time.Millisecond
	fastPeerSyncMeshTimeout         = 8 * time.Second
	fastPeerSyncMaxTrailingPasses   = 3
	fastPeerSyncMaxConcurrency      = 8
	fastPeerSyncBaseCooldown        = 2 * time.Second
	fastPeerSyncMaxCooldown         = 20 * time.Second
	fastPeerSyncFailureThreshold    = 4
	inlineSyncedMsgLimit            = 100
	partialPortableCacheMaxBots     = 16
	partialPortableBufMaxCap        = 64 << 10
)

type partialPortableCacheKey struct {
	kind       string
	hash       string
	sourceHost string
	updatedAt  string
}

var (
	partialPortableBufPool = sync.Pool{
		New: func() any { return bytes.NewBuffer(make([]byte, 0, 1024)) },
	}
	partialPortableCacheMu  sync.RWMutex
	partialPortableSettings struct {
		key partialPortableCacheKey
		raw []byte
	}
	partialPortableBots map[partialPortableCacheKey][]byte
)

// marshalPortablePartialBundle encodes a partial ("settings" or "bots") portable
// bundle using a pooled buffer and caches the immutable JSON bytes keyed by
// (kind, contentHash, sourceHost, updatedAt) to avoid repeated reflection
// json.Marshal when identical snapshots are re-dispatched.
func marshalPortablePartialBundle(kind string, bundle config.PortableBundle) ([]byte, error) {
	hasKey := bundle.ContentHash != ""
	key := partialPortableCacheKey{
		kind:       kind,
		hash:       bundle.ContentHash,
		sourceHost: bundle.SourceHost,
		updatedAt:  bundle.UpdatedAt,
	}
	if hasKey {
		partialPortableCacheMu.RLock()
		if kind == "settings" {
			if partialPortableSettings.key == key && len(partialPortableSettings.raw) > 0 {
				raw := partialPortableSettings.raw
				partialPortableCacheMu.RUnlock()
				return raw, nil
			}
		} else if cached, ok := partialPortableBots[key]; ok && len(cached) > 0 {
			partialPortableCacheMu.RUnlock()
			return cached, nil
		}
		partialPortableCacheMu.RUnlock()
	}

	buf := partialPortableBufPool.Get().(*bytes.Buffer)
	buf.Reset()
	enc := json.NewEncoder(buf)
	err := enc.Encode(bundle)
	var raw []byte
	if err == nil {
		b := buf.Bytes()
		if len(b) > 0 && b[len(b)-1] == '\n' {
			b = b[:len(b)-1]
		}
		raw = make([]byte, len(b))
		copy(raw, b)
	}
	if buf.Cap() <= partialPortableBufMaxCap {
		buf.Reset()
		partialPortableBufPool.Put(buf)
	}
	if err != nil {
		return nil, err
	}

	if hasKey && len(raw) > 0 {
		partialPortableCacheMu.Lock()
		if kind == "settings" {
			partialPortableSettings.key = key
			partialPortableSettings.raw = raw
		} else {
			if partialPortableBots == nil || len(partialPortableBots) >= partialPortableCacheMaxBots {
				partialPortableBots = make(map[partialPortableCacheKey][]byte, partialPortableCacheMaxBots)
			}
			partialPortableBots[key] = raw
		}
		partialPortableCacheMu.Unlock()
	}
	return raw, nil
}

type fastPeerSyncTask struct {
	peer           config.SyncPeerConfig
	doPortable     bool
	doSettingsOnly bool
	botIDs         []string
	portableRaw    []byte
	portableHash   string
	portableKind   string
	doMessages        bool
	doEventLog        bool
	doReadState       bool
	doCompaction      bool
	doPinnedArtifacts bool
	doFiles           bool
	msgUIDs           []string
}

func mergeFastPeerSyncTask(prev, next fastPeerSyncTask) fastPeerSyncTask {
	out := prev
	out.peer = next.peer
	out.doMessages = prev.doMessages || next.doMessages
	out.doEventLog = prev.doEventLog || next.doEventLog
	out.doReadState = prev.doReadState || next.doReadState
	out.doCompaction = prev.doCompaction || next.doCompaction
	out.doPinnedArtifacts = prev.doPinnedArtifacts || next.doPinnedArtifacts
	out.doFiles = prev.doFiles || next.doFiles

	// Latest portable snapshot supersedes previous pending portable payload.
	if next.doPortable || next.doSettingsOnly || len(next.botIDs) > 0 {
		out.doPortable = prev.doPortable || next.doPortable
		out.doSettingsOnly = next.doSettingsOnly && !out.doPortable
		out.botIDs = next.botIDs
		out.portableRaw = next.portableRaw
		out.portableHash = next.portableHash
		out.portableKind = next.portableKind
	}

	if len(next.msgUIDs) > 0 {
		total := min(len(prev.msgUIDs)+len(next.msgUIDs), 64)
		merged := make([]string, 0, total)
		for _, id := range prev.msgUIDs {
			if len(merged) >= 64 {
				break
			}
			dup := false
			for _, ex := range merged {
				if ex == id {
					dup = true
					break
				}
			}
			if !dup {
				merged = append(merged, id)
			}
		}
		for _, id := range next.msgUIDs {
			if len(merged) >= 64 {
				break
			}
			dup := false
			for _, ex := range merged {
				if ex == id {
					dup = true
					break
				}
			}
			if !dup {
				merged = append(merged, id)
			}
		}
		out.msgUIDs = merged
	}
	return out
}

func (s *HTTPServer) ensureFastSyncDispatcherLocked() *coalesce.PeerDispatcher[string, fastPeerSyncTask] {
	if s.fastSyncDispatcher == nil {
		s.fastSyncDispatcher = coalesce.NewPeerDispatcher(coalesce.PeerDispatcherConfig[string, fastPeerSyncTask]{
			Deliver:          s.deliverFastPeerSyncTask,
			Merge:            mergeFastPeerSyncTask,
			SendTimeout:      fastPeerSyncTimeout,
			FailureThreshold: fastPeerSyncFailureThreshold,
			BaseCooldown:     fastPeerSyncBaseCooldown,
			MaxCooldown:      fastPeerSyncMaxCooldown,
		})
	}
	return s.fastSyncDispatcher
}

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
			if m.Role == "assistant" {
				s.hub.ClearRemoteLiveBotForSyncedMessage(m)
				s.hub.NotifySyncedMessagePush(m)
			}
		}
		for _, m := range updated {
			if m.ID == "" || m.BotID == "" || m.Role == "internal" {
				continue
			}
			s.hub.BroadcastLocalSSE("message_updated", m.BotID, m)
			if m.Role == "assistant" {
				s.hub.ClearRemoteLiveBotForSyncedMessage(m)
				s.hub.NotifySyncedMessagePush(m)
			}
		}
		return true
	}
	payload := map[string]any{"messagesSynced": totalAffected, "filesSynced": 0, "conflicts": 0}
	if len(touchedBots) > 0 {
		payload["botIds"] = touchedBots
	}
	s.hub.BroadcastLocalSSE("sync_merged", "", payload)
	for _, m := range inserted {
		if m.ID != "" && m.BotID != "" && m.Role == "assistant" {
			s.hub.ClearRemoteLiveBotForSyncedMessage(m)
		}
	}
	for _, m := range updated {
		if m.ID != "" && m.BotID != "" && m.Role == "assistant" {
			s.hub.ClearRemoteLiveBotForSyncedMessage(m)
		}
	}
	return true
}

func (s *HTTPServer) stopFastPeerSync() {
	s.stopFastPeerSyncContext(context.Background())
}

func (s *HTTPServer) stopFastPeerSyncContext(ctx context.Context) {
	if s == nil {
		return
	}
	s.fastSyncMu.Lock()
	if s.fastSyncTimer != nil {
		s.fastSyncTimer.Stop()
		s.fastSyncTimer = nil
	}
	d := s.fastSyncDispatcher
	s.fastSyncDispatcher = nil
	s.fastSyncPortable = false
	s.fastSyncSettingsOnly = false
	s.fastSyncMessages = false
	s.fastSyncEventLog = false
	s.fastSyncReadState = false
	s.fastSyncCompaction = false
	s.fastSyncPinnedArtifacts = false
	s.fastSyncFiles = false
	s.fastSyncBotIDs = nil
	s.fastSyncMsgUIDs = nil
	s.fastSyncMu.Unlock()

	if d != nil {
		_ = d.CloseContext(ctx)
	}
}

func (s *HTTPServer) portableTrailingCooldown() time.Duration {
	if s.fastSyncDebounceOverride > 0 && s.fastSyncDebounceOverride < defaultPortableTrailingCooldown {
		return s.fastSyncDebounceOverride
	}
	return defaultPortableTrailingCooldown
}

func (s *HTTPServer) fastSyncTrailingCooldown() time.Duration {
	if s != nil && s.fastSyncDebounceOverride > 0 {
		return s.fastSyncDebounceOverride
	}
	return defaultFastPeerSyncDebounce
}

func (s *HTTPServer) hasSentPortableHash(peerKey, hash string) bool {
	if s == nil || peerKey == "" || hash == "" {
		return false
	}
	s.fastSyncSentHashMu.Lock()
	defer s.fastSyncSentHashMu.Unlock()
	return s.fastSyncLastSentHash[peerKey] == hash
}

func (s *HTTPServer) recordSentPortableHash(peerKey, hash string) {
	if s == nil || peerKey == "" || hash == "" {
		return
	}
	s.fastSyncSentHashMu.Lock()
	if s.fastSyncLastSentHash == nil {
		s.fastSyncLastSentHash = make(map[string]string, 8)
	}
	s.fastSyncLastSentHash[peerKey] = hash
	s.fastSyncSentHashMu.Unlock()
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
	if kind == "files" || kind == "pinned_artifacts" {
		s.syncService().InvalidateManifestCache()
		s.scheduleManifestPrewarmDebounced(defaultManifestPrewarmDebounce)
	} else if kind == "portable" || kind == "settings" {
		s.invalidatePortableExportCache()
	}
	if enabled, _ := s.hub.SyncAutoConfig(); !enabled || len(s.configuredPeerHosts()) == 0 {
		return
	}
	ctx := s.serverBaseContext()
	if ctx.Err() != nil {
		return
	}
	s.fastSyncMu.Lock()
	isLeadingPortable := false
	isLeadingRealtime := false
	switch kind {
	case "settings":
		if !s.fastSyncPortable {
			if len(s.fastSyncBotIDs) > 0 {
				s.fastSyncPortable = true
				s.fastSyncSettingsOnly = false
				s.fastSyncBotIDs = nil
			} else {
				s.fastSyncSettingsOnly = true
			}
		}
		isLeadingPortable = true
	case "portable":
		if msgID == "settings" {
			if !s.fastSyncPortable {
				if len(s.fastSyncBotIDs) > 0 {
					s.fastSyncPortable = true
					s.fastSyncSettingsOnly = false
					s.fastSyncBotIDs = nil
				} else {
					s.fastSyncSettingsOnly = true
				}
			}
		} else if botID, isBotDelta := strings.CutPrefix(msgID, "bot:"); isBotDelta && strings.TrimSpace(botID) != "" {
			if !s.fastSyncPortable {
				if s.fastSyncSettingsOnly {
					s.fastSyncPortable = true
					s.fastSyncSettingsOnly = false
					s.fastSyncBotIDs = nil
				} else {
					if s.fastSyncBotIDs == nil {
						s.fastSyncBotIDs = make(map[string]struct{}, 4)
					}
					s.fastSyncBotIDs[strings.TrimSpace(botID)] = struct{}{}
				}
			}
		} else {
			s.fastSyncPortable = true
			s.fastSyncSettingsOnly = false
			s.fastSyncBotIDs = nil
		}
		isLeadingPortable = true
	case "eventlog":
		s.fastSyncEventLog = true
		isLeadingRealtime = true
	case "read_state":
		s.fastSyncEventLog = true
		s.fastSyncReadState = true
		isLeadingRealtime = true
	case "compaction_blocks":
		s.fastSyncEventLog = true
		s.fastSyncCompaction = true
		isLeadingRealtime = true
	case "pinned_artifacts":
		s.fastSyncEventLog = true
		s.fastSyncPinnedArtifacts = true
		s.fastSyncFiles = true
		isLeadingRealtime = true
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
		isLeadingRealtime = true
	default:
		s.fastSyncMu.Unlock()
		return
	}
	if s.fastSyncRunning {
		s.fastSyncMu.Unlock()
		return
	}
	if isLeadingPortable || isLeadingRealtime {
		var (
			cooldown time.Duration
			lastDone time.Time
		)
		if isLeadingPortable {
			cooldown = s.portableTrailingCooldown()
			lastDone = s.fastSyncLastPortableDone
		} else {
			cooldown = s.fastSyncTrailingCooldown()
			lastDone = s.fastSyncLastMsgDone
		}
		sinceLast := time.Since(lastDone)
		if lastDone.IsZero() || sinceLast >= cooldown {
			// Leading-edge 0ms immediate dispatch!
			if s.fastSyncTimer != nil {
				s.fastSyncTimer.Stop()
				s.fastSyncTimer = nil
			}
			s.fastSyncRunning = true
			s.bgWG.Add(1)
			s.fastSyncMu.Unlock()
			go s.runFastPeerSyncWorkerLoop(ctx)
			return
		}
		// Inside short trailing cooldown window: coalesce into 1 trailing push.
		if s.fastSyncTimer == nil {
			wait := cooldown - sinceLast
			if wait < time.Millisecond {
				wait = time.Millisecond
			}
			s.fastSyncTimer = time.AfterFunc(wait, func() {
				s.startFastPeerSyncWorker()
			})
		}
		s.fastSyncMu.Unlock()
		return
	}
	if s.fastSyncTimer != nil {
		s.fastSyncMu.Unlock()
		return
	}
	debounce := s.fastSyncTrailingCooldown()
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
	if s.fastSyncTimer = nil; ctx.Err() != nil || s.fastSyncRunning || (!s.fastSyncPortable && !s.fastSyncSettingsOnly && len(s.fastSyncBotIDs) == 0 && !s.fastSyncMessages && !s.fastSyncEventLog && !s.fastSyncReadState && !s.fastSyncCompaction && !s.fastSyncPinnedArtifacts && !s.fastSyncFiles) {
		s.fastSyncMu.Unlock()
		return
	}
	s.fastSyncRunning = true
	s.bgWG.Add(1)
	s.fastSyncMu.Unlock()
	go s.runFastPeerSyncWorkerLoop(ctx)
}

func (s *HTTPServer) runFastPeerSyncWorkerLoop(ctx context.Context) {
	defer func() {
		s.fastSyncMu.Lock()
		s.fastSyncRunning = false
		hasPortable := s.fastSyncPortable || s.fastSyncSettingsOnly || len(s.fastSyncBotIDs) > 0
		hasOther := s.fastSyncMessages || s.fastSyncEventLog || s.fastSyncReadState || s.fastSyncCompaction || s.fastSyncPinnedArtifacts || s.fastSyncFiles
		if ctx.Err() == nil && (hasPortable || hasOther) && s.fastSyncTimer == nil {
			var wait time.Duration
			if hasPortable {
				wait = s.portableTrailingCooldown()
			} else {
				wait = s.fastSyncTrailingCooldown()
			}
			s.fastSyncTimer = time.AfterFunc(wait, func() {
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
		doSettingsOnly := s.fastSyncSettingsOnly && !doPortable
		var botIDs []string
		if !doPortable && !doSettingsOnly && len(s.fastSyncBotIDs) > 0 {
			botIDs = make([]string, 0, len(s.fastSyncBotIDs))
			for id := range s.fastSyncBotIDs {
				botIDs = append(botIDs, id)
			}
		}
		doMessages := s.fastSyncMessages
		doEventLog := s.fastSyncEventLog
		doReadState := s.fastSyncReadState
		doCompaction := s.fastSyncCompaction
		doPinnedArtifacts := s.fastSyncPinnedArtifacts
		doFiles := s.fastSyncFiles
		var msgUIDs []string
		if len(s.fastSyncMsgUIDs) > 0 {
			msgUIDs = make([]string, 0, len(s.fastSyncMsgUIDs))
			for uid := range s.fastSyncMsgUIDs {
				msgUIDs = append(msgUIDs, uid)
			}
		}
		s.fastSyncPortable = false
		s.fastSyncSettingsOnly = false
		s.fastSyncBotIDs = nil
		s.fastSyncMessages = false
		s.fastSyncEventLog = false
		s.fastSyncReadState = false
		s.fastSyncCompaction = false
		s.fastSyncPinnedArtifacts = false
		s.fastSyncFiles = false
		s.fastSyncMsgUIDs = nil
		s.fastSyncMu.Unlock()
		if !doPortable && !doSettingsOnly && len(botIDs) == 0 && !doMessages && !doEventLog && !doReadState && !doCompaction && !doPinnedArtifacts && !doFiles {
			return
		}
		s.runFastPeerSyncBatch(ctx, doPortable, doSettingsOnly, botIDs, doMessages, doEventLog, doReadState, doCompaction, doPinnedArtifacts, doFiles, msgUIDs)
		now := time.Now()
		s.fastSyncMu.Lock()
		if doPortable || doSettingsOnly || len(botIDs) > 0 {
			s.fastSyncLastPortableDone = now
		}
		if doMessages || doEventLog || doReadState || doCompaction || doPinnedArtifacts {
			s.fastSyncLastMsgDone = now
		}
		morePortable := s.fastSyncPortable || s.fastSyncSettingsOnly || len(s.fastSyncBotIDs) > 0
		moreMsg := s.fastSyncMessages || s.fastSyncEventLog || s.fastSyncReadState || s.fastSyncCompaction || s.fastSyncPinnedArtifacts
		moreFiles := s.fastSyncFiles
		s.fastSyncMu.Unlock()
		if (morePortable || moreMsg) && !moreFiles {
			// Yield to short trailing cooldown timer to coalesce burst writes.
			return
		}
	}
}

func (s *HTTPServer) incompatiblePeerIDs(peers []config.SyncPeerConfig) map[string]bool {
	var incompatible map[string]bool
	s.fleetObsMu.Lock()
	if len(s.fleetPeerObs) > 0 {
		for _, p := range peers {
			if obs, ok := s.fleetPeerObs[p.ID]; ok && obs.Incompatible {
				if incompatible == nil {
					incompatible = make(map[string]bool, 1)
				}
				incompatible[p.ID] = true
			}
		}
	}
	s.fleetObsMu.Unlock()
	return incompatible
}

func (s *HTTPServer) runFastPeerSyncBatch(ctx context.Context, doPortable, doSettingsOnly bool, botIDs []string, doMessages, doEventLog, doReadState, doCompaction, doPinnedArtifacts, doFiles bool, msgUIDs []string) {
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
	incompatible := s.incompatiblePeerIDs(peers)
	svc := s.syncService()

	// Single-export + single-marshal fanout snapshot reuse across all N peers.
	var (
		portableRaw  []byte
		portableHash string
		portableKind string
	)
	if !doFiles && (doPortable || doSettingsOnly || len(botIDs) > 0) {
		if doPortable {
			portableKind = "full"
			if entry, err := s.getOrBuildPortableExport(); err == nil && entry != nil {
				portableHash = entry.snap.Bundle.ContentHash
				portableRaw = entry.snap.JSONBytes
			}
		} else if len(botIDs) > 0 {
			bundle := s.hub.ExportPortableBotsBundle(svc.HostID(), botIDs)
			if len(bundle.Bots) > 0 {
				portableKind = "bots"
				portableHash = bundle.ContentHash
				if raw, err := marshalPortablePartialBundle(portableKind, bundle); err == nil {
					portableRaw = raw
				}
			}
		} else {
			bundle := s.hub.ExportPortableSettingsBundle(svc.HostID())
			portableKind = "settings"
			portableHash = bundle.ContentHash
			if raw, err := marshalPortablePartialBundle(portableKind, bundle); err == nil {
				portableRaw = raw
			}
		}
	}

	s.fastSyncMu.Lock()
	dispatcher := s.ensureFastSyncDispatcherLocked()
	s.fastSyncMu.Unlock()

	for _, p := range peers {
		if ctx.Err() != nil {
			break
		}
		if incompatible[p.ID] {
			continue
		}
		dispatcher.Dispatch(p.ID, fastPeerSyncTask{
			peer:           p,
			doPortable:     doPortable,
			doSettingsOnly: doSettingsOnly,
			botIDs:         botIDs,
			portableRaw:    portableRaw,
			portableHash:   portableHash,
			portableKind:   portableKind,
			doMessages:        doMessages,
			doEventLog:        doEventLog,
			doReadState:       doReadState,
			doCompaction:      doCompaction,
			doPinnedArtifacts: doPinnedArtifacts,
			doFiles:           doFiles,
			msgUIDs:           msgUIDs,
		})
	}
}

func (s *HTTPServer) deliverFastPeerSyncTask(pctx context.Context, _ string, task fastPeerSyncTask) error {
	if s == nil || s.hub == nil {
		return nil
	}
	if s.serverBaseContext().Err() != nil {
		return context.Canceled
	}
	peer := task.peer
	mn := s.hub.MeshNode()

	// Fast-fail offline mesh peers immediately (0ms) instead of blocking on dial timeout.
	// When the peer reconnects on mesh, onMeshPeerConnected triggers triggerPeerReconnectSync.
	peerMeshID, hasMeshID := s.resolveKnownPeerMeshID(peer)
	meshConnected := hasMeshID && s.isMeshPeerConnected(mn, peerMeshID)
	if mn != nil && hasMeshID && !meshConnected && isMeshPeerURL(peer.URL) {
		return nil
	}

	svc := s.syncService()
	meshSynced := false
	if (task.doMessages || task.doEventLog || task.doReadState || task.doCompaction || task.doPinnedArtifacts) && s.hub.MeshSync() != nil && hasMeshID {
		if mn == nil || meshConnected {
			evLog := s.hub.EventLog()
			// Flush the async eventlog mirror worker before capturing genBefore so
			// newly appended messages are already in eventlog.db prior to reconcile.
			flushCtx, flushCancel := context.WithTimeout(pctx, fastPeerSyncFlushTimeout)
			_ = s.hub.FlushEventLog(flushCtx)
			flushCancel()

			for pass := 0; pass <= fastPeerSyncMaxTrailingPasses; pass++ {
				if pctx.Err() != nil {
					if pass > 0 {
						s.scheduleFastPeerSync("messages", "")
					}
					break
				}
				genBefore := evLog.LocalAppendGen()
				meshCtx, meshCancel := context.WithTimeout(pctx, fastPeerSyncMeshTimeout)
				_, err := s.syncPeerViaMesh(meshCtx, peer.ID, peerMeshID)
				meshCancel()
				if err != nil {
					if pass > 0 {
						s.scheduleFastPeerSync("messages", "")
					}
					break
				}
				meshSynced = true
				if evLog == nil {
					break
				}
				// Check whether additional local events were appended (or queued for
				// async mirroring) while the WAN reconciliation was in flight.
				postFlushCtx, postFlushCancel := context.WithTimeout(pctx, fastPeerSyncPostFlushTimeout)
				_ = s.hub.FlushEventLog(postFlushCtx)
				postFlushCancel()
				if evLog.LocalAppendGen() == genBefore {
					break
				}
				if pass == fastPeerSyncMaxTrailingPasses {
					// Sustained burst still producing local writes; schedule one more
					// trailing dispatch so tail messages are never stranded.
					s.scheduleFastPeerSync("messages", "")
				}
			}
		}
	}

	peerHashKey := ""
	wantPortable := task.doPortable || task.doSettingsOnly || len(task.botIDs) > 0
	needPortablePush := wantPortable && len(task.portableRaw) > 0
	if needPortablePush && task.portableHash != "" {
		peerHashKey = strings.ToLower(strings.TrimSpace(peer.ID)) + "|" + task.portableKind
		if s.hasSentPortableHash(peerHashKey, task.portableHash) {
			needPortablePush = false
		}
	}
	needDeltaHTTP := (task.doMessages || task.doReadState || task.doCompaction || task.doPinnedArtifacts) && !meshSynced
	if needHTTP := needPortablePush || task.doFiles || needDeltaHTTP; !needHTTP {
		return nil
	}
	cli, base, tok, cleanup, err := s.dialPeerHTTP(pctx, peer, fastPeerSyncTimeout)
	if err != nil {
		return err
	}
	defer cleanup()
	if task.doFiles {
		pushOpts := syncer.SyncOptions{
			SkipPortable: !wantPortable,
			SkipMedia:    meshSynced,
			SkipMessages: meshSynced,
			SkipDelta:    !task.doMessages && !task.doEventLog && !task.doReadState && !task.doCompaction && !task.doPinnedArtifacts,
		}
		_, err = svc.PushToPeerWithOptions(pctx, cli, base, tok, pushOpts)
		return err
	}
	var pushErr error
	if needPortablePush {
		if _, perr := svc.PushPortableBytesToPeer(pctx, cli, base, tok, task.portableRaw); perr == nil && peerHashKey != "" && task.portableHash != "" {
			s.recordSentPortableHash(peerHashKey, task.portableHash)
		} else if perr != nil {
			pushErr = perr
		}
	}
	if needDeltaHTTP {
		if _, merr := svc.PushDeltaToPeer(pctx, cli, base, tok, peer.ID, task.msgUIDs); merr != nil && pushErr == nil {
			pushErr = merr
		}
	}
	return pushErr
}

func (s *HTTPServer) onPassiveMeshEventSync(peer mesh.PeerID, stats eventlog.ReconcileStats) {
	if s == nil || s.hub == nil || stats.Received <= 0 {
		return
	}
	if !stats.Passive {
		s.peerMeshMu.Lock()
		active := s.activeMeshSync[peer] > 0
		s.peerMeshMu.Unlock()
		if active {
			return
		}
	}
	if stats.Partial {
		s.markMeshReplayDirty(stats.MinReceivedHLC)
	} else {
		s.noteMeshReplayPendingMinHLC(stats.MinReceivedHLC)
	}
	ctx := s.serverBaseContext()
	if ctx.Err() != nil {
		s.markMeshReplayDirty(stats.MinReceivedHLC)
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
	if cleanURL = strings.TrimRight(strings.TrimSpace(cleanURL), "/"); tunnel.IsMeshURL(cleanURL) {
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
	s.resetSyncPeerDispatchers(peer.ID)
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
		meshSynced := false
		if s.hub.MeshSync() != nil {
			if pid, ok := s.resolveKnownPeerMeshID(peer); ok {
				if _, merr := s.syncPeerViaMesh(pctx, peer.ID, pid); merr == nil {
					meshSynced = true
				}
			}
		}
		cli, base, tok, cleanup, err := s.dialPeerHTTP(pctx, peer, 10*time.Second)
		if err != nil {
			return
		}
		defer cleanup()
		svc := s.syncService()
		_, _ = svc.PushPortableToPeer(pctx, cli, base, tok)
		_, _ = svc.PullFromPeerWithOptions(pctx, cli, base, tok, syncer.SyncOptions{
			SkipMedia:    meshSynced,
			SkipMessages: meshSynced,
		})
	}()
}
