package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/eventlog"
	"github.com/jarvisluk/pebble-kit/mesh"
	"bot-hub/internal/state"
	"bot-hub/internal/tunnel"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	metaKeyEventLogMsgHLC        = "eventlog_replay_msg_hlc"
	metaKeyEventLogTaskHLC       = "eventlog_replay_task_hlc"
	metaKeyEventLogMediaHLC      = "eventlog_replay_media_hlc"
	metaKeyEventLogCompactionHLC = "eventlog_replay_compaction_hlc"

	meshSyncFailCooldown     = 15 * time.Second
	meshSyncFailCacheMaxSize = 256
	meshSyncProbeTimeout     = 3 * time.Second
)

type meshSyncFailure struct {
	errMsg string
	at     time.Time
}

type peerMeshEndpoint struct {
	PeerID mesh.PeerID
	Addrs  []string
	TailcatAddr,
	Link string
	UpdatedAt time.Time
}
type MeshSyncPeerResult struct {
	PeerID                 string `json:"peerId"`
	HostID                 string `json:"hostId,omitempty"`
	EventsSent             int    `json:"eventsSent"`
	EventsReceived         int    `json:"eventsReceived"`
	SkippedRanges          int    `json:"skippedRanges"`
	Rounds                 int    `json:"rounds"`
	ReplayedMessages         int    `json:"replayedMessages"`
	ReplayedTaskEvents       int    `json:"replayedTaskEvents"`
	ReplayedCompactionBlocks int    `json:"replayedCompactionBlocks,omitempty"`
	MediaBlobsMaterialized   int    `json:"mediaBlobsMaterialized"`
	MediaBlobsFetched        int    `json:"mediaBlobsFetched"`
	Error                    string `json:"error,omitempty"`
}
type MeshPeerSyncMetrics struct {
	PeerID              string `json:"peerId"`
	HostID              string `json:"hostId,omitempty"`
	LastSuccessAt       string `json:"lastSuccessAt,omitempty"`
	LastAttemptAt       string `json:"lastAttemptAt,omitempty"`
	LastError           string `json:"lastError,omitempty"`
	SyncLagMs           int64  `json:"syncLagMs"`
	ConsecutiveFailures int    `json:"consecutiveFailures"`
	EventsSent          int    `json:"eventsSent"`
	EventsReceived      int    `json:"eventsReceived"`
	Rounds              int    `json:"rounds"`
}
type meshPeerSyncState struct {
	hostID              string
	firstAttemptAt      time.Time
	lastAttemptAt       time.Time
	lastSuccessAt       time.Time
	lastError           string
	consecutiveFailures int
	eventsSent          int
	eventsReceived      int
	rounds              int
}
type MeshSyncSnapshot struct {
	CompletedAt              string                `json:"completedAt,omitempty"`
	PeersSynced              int                   `json:"peersSynced"`
	EventsSent               int                   `json:"eventsSent"`
	EventsReceived           int                   `json:"eventsReceived"`
	ReplayedMessages         int                   `json:"replayedMessages"`
	ReplayedTaskEvents       int                   `json:"replayedTaskEvents"`
	ReplayedCompactionBlocks int                   `json:"replayedCompactionBlocks,omitempty"`
	MediaBlobsMaterialized   int                   `json:"mediaBlobsMaterialized"`
	MediaBlobsFetched        int                   `json:"mediaBlobsFetched"`
	LastError                string                `json:"lastError,omitempty"`
	Peers                    []MeshPeerSyncMetrics `json:"peers,omitempty"`
}

func formatHLCMeta(h eventlog.HLC) string {
	if h.IsZero() {
		return ""
	}
	var buf [128]byte
	b := strconv.AppendInt(buf[:0], h.PhysicalMs, 10)
	b = append(b, ':')
	b = strconv.AppendUint(b, uint64(h.Logical), 10)
	b = append(b, ':')
	pos := len(b)
	b = b[:pos+64]
	hex.Encode(b[pos:], h.Peer[:])
	return string(b)
}
func parseHLCMeta(raw string) (eventlog.HLC, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return eventlog.HLC{}, false
	}
	c1 := strings.IndexByte(s, ':')
	if c1 <= 0 {
		return eventlog.HLC{}, false
	}
	rest := s[c1+1:]
	c2 := strings.IndexByte(rest, ':')
	var seqStr, peerHex string
	if c2 < 0 {
		seqStr = rest
	} else {
		seqStr = rest[:c2]
		peerHex = rest[c2+1:]
		if strings.IndexByte(peerHex, ':') >= 0 {
			return eventlog.HLC{}, false
		}
	}
	ms, err := strconv.ParseInt(s[:c1], 10, 64)
	if err != nil {
		return eventlog.HLC{}, false
	}
	seq64, err := strconv.ParseUint(seqStr, 10, 32)
	if err != nil {
		return eventlog.HLC{}, false
	}
	var peer [32]byte
	if len(peerHex) == 64 {
		var hexBuf [64]byte
		copy(hexBuf[:], peerHex)
		if n, derr := hex.Decode(peer[:], hexBuf[:]); derr != nil || n != 32 {
			peer = [32]byte{}
		}
	}
	return eventlog.HLC{PhysicalMs: ms, Logical: uint32(seq64), Peer: peer}, true
}
func loadHLCMeta(store *state.Store, key string) (eventlog.HLC, bool) {
	if store == nil {
		return eventlog.HLC{}, false
	}
	return parseHLCMeta(store.GetMeta(key))
}
func saveHLCMeta(store *state.Store, key string, h eventlog.HLC) {
	if store == nil || h.IsZero() {
		return
	}
	_ = store.SetMeta(key, formatHLCMeta(h))
}
func isUnspecifiedAddrHost(host string) bool {
	h := strings.TrimSpace(strings.Trim(host, "[]"))
	if h == "" || h == "0.0.0.0" || h == "::" {
		return true
	}
	if ip := net.ParseIP(h); ip != nil && ip.IsUnspecified() {
		return true
	}
	return false
}
func isBenchmarkTUNHost(host string) bool {
	ip := net.ParseIP(strings.TrimSpace(strings.Trim(host, "[]")))
	if ip == nil {
		return false
	}
	ip4 := ip.To4()
	return ip4 != nil && ip4[0] == 198 && (ip4[1]&0xFE) == 18
}
func collectConcretePeerAddrs(peerURL string, listenAddrs []string, meshLink string) []string {
	var fallbackHost string
	if u, err := url.Parse(strings.TrimSpace(peerURL)); err == nil && (strings.EqualFold(u.Scheme, "http") || strings.EqualFold(u.Scheme, "https")) {
		fallbackHost = strings.TrimSpace(u.Hostname())
	}
	candidates := make([]string, 0, len(listenAddrs)+1)
	if strings.TrimSpace(meshLink) != "" {
		if parsed, err := tunnel.ParseMeshLinkFull(strings.TrimSpace(meshLink)); err == nil {
			candidates = append(candidates, parsed.AllAddrs()...)
		}
	}
	candidates = append(candidates, listenAddrs...)
	seen := make(map[string]struct{}, len(candidates))
	out := make([]string, 0, len(candidates))
	addUnique := func(a string) {
		if a = strings.TrimSpace(a); a == "" {
			return
		}
		if _, ok := seen[a]; ok {
			return
		}
		seen[a] = struct{}{}
		out = append(out, a)
	}
	for _, cand := range candidates {
		if cand = strings.TrimSpace(cand); cand == "" {
			continue
		}
		host, port, err := net.SplitHostPort(cand)
		if err != nil {
			continue
		}
		if !isUnspecifiedAddrHost(host) {
			if isBenchmarkTUNHost(host) {
				continue
			}
			addUnique(cand)
			continue
		}
		if fallbackHost != "" && !isUnspecifiedAddrHost(fallbackHost) && !isBenchmarkTUNHost(fallbackHost) {
			addUnique(net.JoinHostPort(fallbackHost, port))
		}
	}
	return out
}
func (s *HTTPServer) recordDiscoveredPeerMesh(p config.SyncPeerConfig, rawPeerID string, listenAddrs []string, meshLink string) {
	if s == nil {
		return
	}
	pid, err := mesh.ParsePeerID(rawPeerID)
	if err != nil || pid.IsZero() {
		return
	}
	addrs := collectConcretePeerAddrs(p.URL, listenAddrs, meshLink)
	var tailcatAddr string
	if strings.TrimSpace(meshLink) != "" {
		if parsed, perr := tunnel.ParseMeshLinkFull(strings.TrimSpace(meshLink)); perr == nil {
			tailcatAddr = parsed.TailcatAddr
		}
	}
	if s.hub != nil {
		if mn := s.hub.MeshNode(); mn != nil && pid != mn.PeerID() {
			if len(addrs) > 0 {
				mn.PreferPeerAddr(pid, addrs...)
				if hasMeshPeerLANCandidate(mn, pid) {
					s.clearPeerMeshUpgradeCooldown(pid)
				}
				curAddr := mn.PeerRemoteAddr(pid)
				curClass := tunnel.ClassifyMeshPeer(mn, pid, curAddr)
				if curAddr == nil || tunnel.IsMeshUnderlayAddr(curAddr) || (curClass != tunnel.ClassLAN && curClass != tunnel.ClassLoopback) {
					if hasMeshPeerLANCandidate(mn, pid) {
						go func(nodeRef *mesh.Node, targetPeer mesh.PeerID) {
							uctx, ucancel := context.WithTimeout(s.serverBaseContext(), 2*time.Second)
							defer ucancel()
							nodeRef.UpgradePeerToDirectLAN(uctx, targetPeer)
						}(mn, pid)
					}
				}
			}
			if tailcatAddr != "" {
				mn.AddPeerUnderlay(pid, tunnel.TailcatUnderlayKind, tailcatAddr)
			}
		}
		updatedByMerge := false
		if strings.TrimSpace(p.ID) != "" {
			s.hub.RegisterDeviceMeshPeer(p.ID, pid, addrs...)
			if updatedURL := mergeDiscoveredMeshPeerURL(p.URL, pid, addrs, tailcatAddr); updatedURL != "" {
				updatedByMerge = s.hub.UpdateClusterPeerURL(p.ID, updatedURL)
			}
		}
		if !updatedByMerge && len(addrs) > 0 {
			for _, a := range addrs {
				if h, _, herr := net.SplitHostPort(a); herr == nil {
					if ip := net.ParseIP(strings.Trim(h, "[]")); ip == nil || !ip.IsLoopback() {
						s.hub.RefreshPeerMeshEndpoint(p.ID, pid, a)
						break
					}
				}
			}
		}
	}
	key := strings.ToLower(strings.TrimSpace(p.ID))
	if key == "" {
		return
	}
	s.peerMeshMu.Lock()
	if s.peerMeshEndpoints == nil {
		s.peerMeshEndpoints = make(map[string]peerMeshEndpoint)
	}
	s.peerMeshEndpoints[key] = peerMeshEndpoint{PeerID: pid, Addrs: addrs, TailcatAddr: tailcatAddr, Link: strings.TrimSpace(meshLink), UpdatedAt: time.Now().UTC()}
	delete(s.meshSyncFailCache, pid)
	pm := make(map[mesh.PeerID]struct{}, len(s.peerMeshEndpoints))
	for _, ep := range s.peerMeshEndpoints {
		if !ep.PeerID.IsZero() {
			pm[ep.PeerID] = struct{}{}
		}
	}
	s.peerMeshTrustSnap.Store(&pm)
	s.peerMeshMu.Unlock()
}
func mergeDiscoveredMeshPeerURL(rawURL string, pid mesh.PeerID, addrs []string, discoveredTailcat string) string {
	trimmed := strings.TrimRight(strings.TrimSpace(rawURL), "/")
	cleanURL, tok := tunnel.ExtractTokenFromLink(trimmed)
	cleanURL = strings.TrimRight(strings.TrimSpace(cleanURL), "/")
	if !tunnel.IsMeshURL(cleanURL) {
		return ""
	}
	parsed, err := tunnel.ParseMeshLinkFull(cleanURL)
	if err != nil || parsed.Peer == nil || *parsed.Peer != pid {
		return ""
	}
	nextAddr := strings.TrimSpace(parsed.Addr)
	var nextExtras []string
	if len(addrs) > 0 && strings.TrimSpace(addrs[0]) != "" {
		nextAddr = strings.TrimSpace(addrs[0])
		nextExtras = addrs[1:]
	} else {
		nextExtras = parsed.ExtraAddrs
	}
	nextTailcat := strings.TrimSpace(parsed.TailcatAddr)
	if strings.TrimSpace(discoveredTailcat) != "" {
		nextTailcat = strings.TrimSpace(discoveredTailcat)
	}
	rebuilt := tunnel.FormatMeshLinkWithOptions(pid, nextAddr, mesh.PeerLinkOptions{Relay: parsed.Relay, TailcatAddr: nextTailcat, ExtraAddrs: nextExtras})
	if rebuilt == cleanURL {
		return ""
	}
	if tok != "" {
		rebuilt += "#token=" + url.QueryEscape(tok)
	}
	return rebuilt
}
func (s *HTTPServer) mergeDiscoveredPeerEndpointLocked(mn *mesh.Node, peerID mesh.PeerID, ep peerMeshEndpoint) {
	if mn == nil || peerID.IsZero() || ep.PeerID != peerID {
		return
	}
	if len(ep.Addrs) > 0 {
		mn.AddPeer(ep.PeerID, ep.Addrs...)
	}
	if ep.TailcatAddr != "" {
		mn.AddPeerUnderlay(ep.PeerID, tunnel.TailcatUnderlayKind, ep.TailcatAddr)
	}
}
func (s *HTTPServer) resolvePeerMeshID(ctx context.Context, p config.SyncPeerConfig) (mesh.PeerID, bool) {
	if s == nil {
		return mesh.ZeroPeerID, false
	}
	key := strings.ToLower(strings.TrimSpace(p.ID))
	var discoveredEp peerMeshEndpoint
	var hasDiscoveredEp bool
	if key != "" {
		s.peerMeshMu.Lock()
		discoveredEp, hasDiscoveredEp = s.peerMeshEndpoints[key]
		s.peerMeshMu.Unlock()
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
					if hasDiscoveredEp {
						s.mergeDiscoveredPeerEndpointLocked(mn, *parsed.Peer, discoveredEp)
					}
				}
			}
			return *parsed.Peer, true
		}
	}
	if hasDiscoveredEp && !discoveredEp.PeerID.IsZero() {
		if s.hub != nil {
			if mn := s.hub.MeshNode(); mn != nil {
				s.mergeDiscoveredPeerEndpointLocked(mn, discoveredEp.PeerID, discoveredEp)
			}
		}
		return discoveredEp.PeerID, true
	}
	if pr := s.probePeerClusterStatus(ctx, p); pr.meshPeerID != "" {
		if pid, err := mesh.ParsePeerID(pr.meshPeerID); err == nil && !pid.IsZero() {
			return pid, true
		}
	}
	return mesh.ZeroPeerID, false
}
func (s *HTTPServer) recordMeshSyncFailure(peerID mesh.PeerID, errMsg string, now time.Time) {
	if s == nil || peerID.IsZero() {
		return
	}
	s.peerMeshMu.Lock()
	if s.meshSyncFailCache == nil {
		s.meshSyncFailCache = make(map[mesh.PeerID]meshSyncFailure)
	} else if len(s.meshSyncFailCache) >= meshSyncFailCacheMaxSize {
		for k, v := range s.meshSyncFailCache {
			if now.Sub(v.at) >= meshSyncFailCooldown {
				delete(s.meshSyncFailCache, k)
			}
		}
		if len(s.meshSyncFailCache) >= meshSyncFailCacheMaxSize {
			clear(s.meshSyncFailCache)
		}
	}
	s.meshSyncFailCache[peerID] = meshSyncFailure{errMsg: errMsg, at: now}
	s.peerMeshMu.Unlock()
}
func (s *HTTPServer) clearMeshSyncFailure(peerID mesh.PeerID) {
	if s == nil || peerID.IsZero() {
		return
	}
	s.peerMeshMu.Lock()
	delete(s.meshSyncFailCache, peerID)
	s.peerMeshMu.Unlock()
}
func (s *HTTPServer) cachedUnreachableMeshSync(peerID mesh.PeerID, hostID string, connected map[mesh.PeerID]struct{}, now time.Time) (MeshSyncPeerResult, bool) {
	if s == nil || peerID.IsZero() {
		return MeshSyncPeerResult{}, false
	}
	if _, isConn := connected[peerID]; isConn {
		s.clearMeshSyncFailure(peerID)
		return MeshSyncPeerResult{}, false
	}
	s.peerMeshMu.Lock()
	f, ok := s.meshSyncFailCache[peerID]
	if ok && now.Sub(f.at) >= meshSyncFailCooldown {
		delete(s.meshSyncFailCache, peerID)
		ok = false
	}
	s.peerMeshMu.Unlock()
	if !ok {
		return MeshSyncPeerResult{}, false
	}
	return MeshSyncPeerResult{
		PeerID: peerID.String(),
		HostID: strings.TrimSpace(hostID),
		Error:  f.errMsg,
	}, true
}
func (s *HTTPServer) resolvePeerMeshIDFast(p config.SyncPeerConfig) (mesh.PeerID, bool) {
	if s == nil {
		return mesh.ZeroPeerID, false
	}
	key := strings.ToLower(strings.TrimSpace(p.ID))
	var discoveredEp peerMeshEndpoint
	var hasDiscoveredEp bool
	if key != "" {
		s.peerMeshMu.Lock()
		discoveredEp, hasDiscoveredEp = s.peerMeshEndpoints[key]
		s.peerMeshMu.Unlock()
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
					if hasDiscoveredEp {
						s.mergeDiscoveredPeerEndpointLocked(mn, *parsed.Peer, discoveredEp)
					}
				}
			}
			return *parsed.Peer, true
		}
	}
	if hasDiscoveredEp && !discoveredEp.PeerID.IsZero() {
		if s.hub != nil {
			if mn := s.hub.MeshNode(); mn != nil {
				s.mergeDiscoveredPeerEndpointLocked(mn, discoveredEp.PeerID, discoveredEp)
			}
		}
		return discoveredEp.PeerID, true
	}
	return mesh.ZeroPeerID, false
}
func (s *HTTPServer) syncPeerViaMesh(ctx context.Context, hostID string, peerID mesh.PeerID) (MeshSyncPeerResult, error) {
	trimmedHost := strings.TrimSpace(hostID)
	res := MeshSyncPeerResult{PeerID: peerID.String(), HostID: trimmedHost}
	if s == nil || s.hub == nil {
		return res, errors.New("hub unavailable")
	}
	ms := s.hub.MeshSync()
	if ms == nil {
		return res, errors.New("mesh eventlog sync unavailable")
	}
	if bridge := s.hub.EventLogBridge(); bridge == nil {
		return res, errors.New("eventlog bridge unavailable")
	}
	if peerID.IsZero() {
		return res, mesh.ErrInvalidPeerID
	}
	out, err, _ := s.meshSyncSF.Do(ctx, peerID, func() (MeshSyncPeerResult, error) {
		r := MeshSyncPeerResult{PeerID: peerID.String(), HostID: trimmedHost}
		// Ensure any asynchronously queued local messages/events are committed to
		// eventlog.db before opening the Negentropy reconciliation stream. Without
		// this flush, leading-edge 0ms dispatch can reconcile before the async
		// eventlog mirror worker commits the message, returning Sent=0 and stranding
		// the message until the next periodic sync.
		flushCtx, flushCancel := context.WithTimeout(ctx, fastPeerSyncFlushTimeout)
		_ = s.hub.FlushEventLog(flushCtx)
		flushCancel()
		s.peerMeshMu.Lock()
		if s.activeMeshSync == nil {
			s.activeMeshSync = make(map[mesh.PeerID]int)
		}
		s.activeMeshSync[peerID]++
		s.peerMeshMu.Unlock()
		var preSyncAddr net.Addr
		if mn := s.hub.MeshNode(); mn != nil {
			preSyncAddr = mn.PeerRemoteAddr(peerID)
		}
		stats, serr := ms.SyncEventLog(ctx, peerID)
		s.peerMeshMu.Lock()
		if n := s.activeMeshSync[peerID]; n <= 1 {
			delete(s.activeMeshSync, peerID)
		} else {
			s.activeMeshSync[peerID] = n - 1
		}
		s.peerMeshMu.Unlock()
		if serr != nil {
			r.EventsSent = stats.Sent
			r.EventsReceived = stats.Received
			r.SkippedRanges = stats.SkippedRanges
			r.Rounds = stats.Rounds
			if stats.Received > 0 {
				stats.Partial = true
				s.markMeshReplayDirty(stats.MinReceivedHLC)
				if baseCtx := s.serverBaseContext(); baseCtx.Err() == nil {
					rctx, rcancel := context.WithTimeout(baseCtx, 10*time.Second)
					replayed, rerr := s.replayMeshEventLog(rctx, peerID, stats)
					rcancel()
					if rerr == nil {
						r.ReplayedMessages = replayed.ReplayedMessages
						r.ReplayedTaskEvents = replayed.ReplayedTaskEvents
						r.ReplayedCompactionBlocks = replayed.ReplayedCompactionBlocks
						r.MediaBlobsMaterialized = replayed.MediaBlobsMaterialized
						r.MediaBlobsFetched = replayed.MediaBlobsFetched
					}
				}
			}
			if ctx.Err() == nil {
				if mn := s.hub.MeshNode(); mn != nil {
					addr := preSyncAddr
					if addr == nil {
						addr = mn.PeerRemoteAddr(peerID)
					}
					if tunnel.IsDirectWANMeshAddr(addr) {
						mn.ReportDirectPathFailure(peerID, serr)
					}
				}
			}
			r.Error = serr.Error()
			s.recordMeshSyncFailure(peerID, serr.Error(), time.Now())
			s.recordMeshSyncSnapshot([]MeshSyncPeerResult{r}, serr.Error())
			return r, serr
		}
		if mn := s.hub.MeshNode(); mn != nil && tunnel.IsDirectWANMeshAddr(mn.PeerRemoteAddr(peerID)) {
			mn.ReportDirectPathSuccess(peerID)
		}
		s.clearMeshSyncFailure(peerID)
		r.EventsSent = stats.Sent
		r.EventsReceived = stats.Received
		r.SkippedRanges = stats.SkippedRanges
		r.Rounds = stats.Rounds
		replayed, rerr := s.replayMeshEventLog(ctx, peerID, stats)
		if rerr != nil {
			r.Error = rerr.Error()
			s.recordMeshSyncSnapshot([]MeshSyncPeerResult{r}, rerr.Error())
			return r, rerr
		}
		r.ReplayedMessages = replayed.ReplayedMessages
		r.ReplayedTaskEvents = replayed.ReplayedTaskEvents
		r.ReplayedCompactionBlocks = replayed.ReplayedCompactionBlocks
		r.MediaBlobsMaterialized = replayed.MediaBlobsMaterialized
		r.MediaBlobsFetched = replayed.MediaBlobsFetched
		s.recordMeshSyncSnapshot([]MeshSyncPeerResult{r}, "")
		return r, nil
	})
	if out.PeerID == "" {
		out.PeerID = peerID.String()
	}
	if out.HostID == "" {
		out.HostID = trimmedHost
	}
	if err != nil && out.Error == "" {
		out.Error = err.Error()
	}
	return out, err
}
func (s *HTTPServer) fetchBlobFromMeshPeers(ctx context.Context, primaryPeer mesh.PeerID, hash [32]byte) error {
	if s == nil || s.hub == nil {
		return errors.New("hub unavailable")
	}
	ms := s.hub.MeshSync()
	if ms == nil {
		return errors.New("mesh sync unavailable")
	}
	tried := make(map[mesh.PeerID]struct{}, 4)
	var lastErr error
	tryPeer := func(pid mesh.PeerID) bool {
		if pid.IsZero() {
			return false
		}
		if _, seen := tried[pid]; seen {
			return false
		}
		tried[pid] = struct{}{}
		_, err := ms.FetchBlob(ctx, pid, hash)
		if err == nil {
			return true
		}
		lastErr = err
		return false
	}
	if tryPeer(primaryPeer) {
		return nil
	}
	if mn := s.hub.MeshNode(); mn != nil {
		for _, pid := range mn.ConnectedPeers() {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if tryPeer(pid) {
				return nil
			}
		}
	}
	for _, peer := range s.configuredPeerHosts() {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if pid, ok := s.resolveKnownPeerMeshID(peer); ok {
			if tryPeer(pid) {
				return nil
			}
		}
	}
	if lastErr != nil {
		return lastErr
	}
	return eventlog.ErrBlobNotFound
}
func (s *HTTPServer) markMeshReplayDirty(minHLC eventlog.HLC) {
	if s == nil {
		return
	}
	s.meshReplayMu.Lock()
	s.meshReplayDirty = true
	if !minHLC.IsZero() && (s.meshReplayDirtyMinHLC.IsZero() || minHLC.Compare(s.meshReplayDirtyMinHLC) < 0) {
		s.meshReplayDirtyMinHLC = minHLC
	}
	s.meshReplayMu.Unlock()
}

func (s *HTTPServer) noteMeshReplayPendingMinHLC(minHLC eventlog.HLC) {
	if s == nil || minHLC.IsZero() {
		return
	}
	s.meshReplayMu.Lock()
	if s.meshReplayPendingMinHLC.IsZero() || minHLC.Compare(s.meshReplayPendingMinHLC) < 0 {
		s.meshReplayPendingMinHLC = minHLC
	}
	s.meshReplayMu.Unlock()
}

func foldMinHLC(cur, cand eventlog.HLC) eventlog.HLC {
	if cand.IsZero() {
		return cur
	}
	if cur.IsZero() || cand.Compare(cur) < 0 {
		return cand
	}
	return cur
}

func (s *HTTPServer) replayMeshEventLog(ctx context.Context, peerID mesh.PeerID, stats eventlog.ReconcileStats) (MeshSyncPeerResult, error) {
	var res MeshSyncPeerResult
	if s == nil || s.hub == nil {
		return res, errors.New("hub unavailable")
	}
	bridge := s.hub.EventLogBridge()
	if bridge == nil {
		return res, errors.New("eventlog bridge unavailable")
	}
	s.meshReplayMu.Lock()
	defer s.meshReplayMu.Unlock()
	evLog := s.hub.EventLog()
	ms := s.hub.MeshSync()
	mediaDir := strings.TrimSpace(s.hub.MediaDir())
	wantMedia := ms != nil && !peerID.IsZero() && mediaDir != ""
	var (
		evGen     uint64
		remoteGen uint64
	)
	if evLog != nil {
		evGen = evLog.LocalAppendGen()
		remoteGen = evLog.RemoteIngestGen()
		// Zero-SQLite fast path: when reconciliation received 0 new events and
		// eventlog.db has had no commits since the last clean replay pass with
		// the same media mode (and no prior failed/partial syncs or media blobs
		// need retry), all cursors are already caught up.
		if stats.Received == 0 && s.meshReplayInit && !s.meshReplayDirty && s.meshReplayWantMedia == wantMedia && (!wantMedia || !s.meshReplayMediaDirty) && evGen == s.meshReplayLastGen && remoteGen == s.meshReplayLastRemoteGen {
			return res, nil
		}
	}
	store := s.hub.Store()
	origMsgCursor, origHasMsgCursor := loadHLCMeta(store, metaKeyEventLogMsgHLC)
	origTaskCursor, origHasTaskCursor := loadHLCMeta(store, metaKeyEventLogTaskHLC)
	origMediaCursor, origHasMediaCursor := loadHLCMeta(store, metaKeyEventLogMediaHLC)
	origCompCursor, origHasCompCursor := loadHLCMeta(store, metaKeyEventLogCompactionHLC)
	mediaCursorCaughtUp := !wantMedia || (origHasMediaCursor && !s.meshReplayMediaDirty && origMediaCursor.Compare(origMsgCursor) >= 0 && origMediaCursor.Compare(origTaskCursor) >= 0)
	canUseReceivedFastPath := len(stats.ReceivedEvents) > 0 &&
		len(stats.ReceivedEvents) == stats.Received &&
		!stats.Partial &&
		s.meshReplayInit &&
		!s.meshReplayDirty &&
		origHasMsgCursor && origHasTaskCursor && origHasCompCursor && mediaCursorCaughtUp &&
		evLog != nil &&
		stats.IngestBatches > 0 &&
		remoteGen == s.meshReplayLastRemoteGen+uint64(stats.IngestBatches)

	effectiveStats := stats
	if s.meshReplayDirty && !s.meshReplayDirtyMinHLC.IsZero() {
		effectiveStats.MinReceivedHLC = foldMinHLC(effectiveStats.MinReceivedHLC, s.meshReplayDirtyMinHLC)
		if effectiveStats.Received == 0 {
			effectiveStats.Received = 1
		}
	}
	if !canUseReceivedFastPath && !s.meshReplayPendingMinHLC.IsZero() {
		effectiveStats.MinReceivedHLC = foldMinHLC(effectiveStats.MinReceivedHLC, s.meshReplayPendingMinHLC)
		if effectiveStats.Received == 0 {
			effectiveStats.Received = 1
		}
	}
	markFailed := func() {
		s.meshReplayDirty = true
		s.meshReplayDirtyMinHLC = foldMinHLC(s.meshReplayDirtyMinHLC, effectiveStats.MinReceivedHLC)
	}
	msgCursor := replayCursorForSync(origMsgCursor, origHasMsgCursor, effectiveStats)
	taskCursor := replayCursorForSync(origTaskCursor, origHasTaskCursor, effectiveStats)
	mediaCursor := replayCursorForSync(origMediaCursor, origHasMediaCursor, effectiveStats)
	compCursor := replayCursorForSync(origCompCursor, origHasCompCursor, effectiveStats)
	minCursor := msgCursor
	if taskCursor.Compare(minCursor) < 0 {
		minCursor = taskCursor
	}
	if compCursor.Compare(minCursor) < 0 {
		minCursor = compCursor
	}
	if wantMedia && mediaCursor.Compare(minCursor) < 0 {
		minCursor = mediaCursor
	}
	var (
		msgRes   state.ReplayMessagesResult
		taskRes  state.ReplayTaskEventsResult
		mediaRes state.ReplayMediaBlobsResult
		compRes  state.ReplayCompactionBlocksResult
		err      error
	)
	if canUseReceivedFastPath {
		sortedEvs := state.SortEventsByHLC(stats.ReceivedEvents)
		var msgEvs, taskEvs, mediaEvs, compEvs []eventlog.Event
		for _, ev := range sortedEvs {
			switch ev.Kind {
			case state.EventKindMsgAppended:
				msgEvs = append(msgEvs, ev)
			case state.EventKindTaskEvent:
				taskEvs = append(taskEvs, ev)
			case state.EventKindMediaBlob:
				if wantMedia {
					mediaEvs = append(mediaEvs, ev)
				}
			case state.EventKindCompactionBlockUpserted, state.EventKindCompactionBlockSuperseded:
				compEvs = append(compEvs, ev)
			}
		}
		var maxHLC eventlog.HLC
		if len(sortedEvs) > 0 {
			maxHLC = sortedEvs[len(sortedEvs)-1].HLC
		}
		if msgRes, err = bridge.ReplayMessageEvents(msgEvs); err != nil {
			markFailed()
			return res, err
		}
		if !maxHLC.IsZero() && maxHLC.Compare(msgRes.LastHLC) > 0 {
			msgRes.LastHLC = maxHLC
		}
		if taskRes, err = bridge.ReplayTaskEventSlice(ctx, taskEvs); err != nil {
			markFailed()
			return res, err
		}
		if !maxHLC.IsZero() && maxHLC.Compare(taskRes.LastHLC) > 0 {
			taskRes.LastHLC = maxHLC
		}
		if compRes, err = bridge.ReplayCompactionBlockEvents(compEvs); err != nil {
			markFailed()
			return res, err
		}
		if !maxHLC.IsZero() && maxHLC.Compare(compRes.LastHLC) > 0 {
			compRes.LastHLC = maxHLC
		}
		if wantMedia {
			if mediaRes, err = bridge.ReplayMediaBlobEvents(ctx, mediaDir, mediaEvs, func(fctx context.Context, hash [32]byte) error {
				return s.fetchBlobFromMeshPeers(fctx, peerID, hash)
			}); err != nil {
				markFailed()
				return res, err
			}
			if mediaRes.Failed == 0 && !maxHLC.IsZero() && maxHLC.Compare(mediaRes.LastHLC) > 0 {
				mediaRes.LastHLC = maxHLC
			}
		}
	} else if evLog != nil {
		allEvents, qErr := evLog.QueryAll(ctx, minCursor, 0)
		if qErr != nil {
			markFailed()
			return res, qErr
		}
		var msgEvs, taskEvs, mediaEvs, compEvs []eventlog.Event
		for _, ev := range allEvents {
			switch ev.Kind {
			case state.EventKindMsgAppended:
				if ev.HLC.Compare(msgCursor) > 0 {
					msgEvs = append(msgEvs, ev)
				}
			case state.EventKindTaskEvent:
				if ev.HLC.Compare(taskCursor) > 0 {
					taskEvs = append(taskEvs, ev)
				}
			case state.EventKindMediaBlob:
				if wantMedia && ev.HLC.Compare(mediaCursor) > 0 {
					mediaEvs = append(mediaEvs, ev)
				}
			case state.EventKindCompactionBlockUpserted, state.EventKindCompactionBlockSuperseded:
				if ev.HLC.Compare(compCursor) > 0 {
					compEvs = append(compEvs, ev)
				}
			}
		}
		var maxHLC eventlog.HLC
		if len(allEvents) > 0 {
			maxHLC = allEvents[len(allEvents)-1].HLC
		}
		if msgRes, err = bridge.ReplayMessageEvents(msgEvs); err != nil {
			markFailed()
			return res, err
		}
		if !maxHLC.IsZero() && maxHLC.Compare(msgRes.LastHLC) > 0 {
			msgRes.LastHLC = maxHLC
		}
		if taskRes, err = bridge.ReplayTaskEventSlice(ctx, taskEvs); err != nil {
			markFailed()
			return res, err
		}
		if !maxHLC.IsZero() && maxHLC.Compare(taskRes.LastHLC) > 0 {
			taskRes.LastHLC = maxHLC
		}
		if compRes, err = bridge.ReplayCompactionBlockEvents(compEvs); err != nil {
			markFailed()
			return res, err
		}
		if !maxHLC.IsZero() && maxHLC.Compare(compRes.LastHLC) > 0 {
			compRes.LastHLC = maxHLC
		}
		if wantMedia {
			if mediaRes, err = bridge.ReplayMediaBlobEvents(ctx, mediaDir, mediaEvs, func(fctx context.Context, hash [32]byte) error {
				return s.fetchBlobFromMeshPeers(fctx, peerID, hash)
			}); err != nil {
				markFailed()
				return res, err
			}
			if mediaRes.Failed == 0 && !maxHLC.IsZero() && maxHLC.Compare(mediaRes.LastHLC) > 0 {
				mediaRes.LastHLC = maxHLC
			}
		}
	} else {
		if msgRes, err = bridge.ReplayMessages(ctx, "", msgCursor, 0); err != nil {
			markFailed()
			return res, err
		}
		if taskRes, err = bridge.ReplayTaskEvents(ctx, "", taskCursor, 0); err != nil {
			markFailed()
			return res, err
		}
		if compRes, err = bridge.ReplayCompactionBlocks(ctx, "", compCursor, 0); err != nil {
			markFailed()
			return res, err
		}
		if wantMedia {
			if mediaRes, err = bridge.ReplayMediaBlobs(ctx, mediaDir, mediaCursor, 0, func(fctx context.Context, hash [32]byte) error {
				return s.fetchBlobFromMeshPeers(fctx, peerID, hash)
			}); err != nil {
				markFailed()
				return res, err
			}
		}
	}
	res.ReplayedMessages = msgRes.Imported
	res.ReplayedTaskEvents = taskRes.Imported
	res.ReplayedCompactionBlocks = compRes.Imported + compRes.Superseded
	res.MediaBlobsMaterialized = mediaRes.Materialized
	res.MediaBlobsFetched = mediaRes.Fetched
	metaUpdates := make(map[string]string, 4)
	if !msgRes.LastHLC.IsZero() && (!origHasMsgCursor || msgRes.LastHLC.Compare(origMsgCursor) > 0) {
		metaUpdates[metaKeyEventLogMsgHLC] = formatHLCMeta(msgRes.LastHLC)
	}
	if !taskRes.LastHLC.IsZero() && (!origHasTaskCursor || taskRes.LastHLC.Compare(origTaskCursor) > 0) {
		metaUpdates[metaKeyEventLogTaskHLC] = formatHLCMeta(taskRes.LastHLC)
	}
	if !compRes.LastHLC.IsZero() && (!origHasCompCursor || compRes.LastHLC.Compare(origCompCursor) > 0) {
		metaUpdates[metaKeyEventLogCompactionHLC] = formatHLCMeta(compRes.LastHLC)
	}
	if wantMedia && !mediaRes.LastHLC.IsZero() && (!origHasMediaCursor || mediaRes.LastHLC.Compare(origMediaCursor) > 0) {
		metaUpdates[metaKeyEventLogMediaHLC] = formatHLCMeta(mediaRes.LastHLC)
	}
	if store != nil && len(metaUpdates) > 0 {
		_ = store.SetMetaBatch(metaUpdates)
	}
	if wantMedia {
		s.meshReplayMediaDirty = mediaRes.Failed > 0
	}
	if evLog != nil && mediaRes.Failed == 0 {
		s.meshReplayLastGen = evGen
		s.meshReplayLastRemoteGen = remoteGen
		s.meshReplayInit = true
		s.meshReplayDirty = false
		s.meshReplayDirtyMinHLC = eventlog.HLC{}
		s.meshReplayPendingMinHLC = eventlog.HLC{}
		s.meshReplayWantMedia = wantMedia
	}
	if res.ReplayedTaskEvents > 0 {
		s.hub.InvalidateTaskPlacementCache("")
	}
	if res.ReplayedMessages > 0 || res.ReplayedTaskEvents > 0 || res.ReplayedCompactionBlocks > 0 || res.MediaBlobsMaterialized > 0 {
		s.hub.InvalidateBotStatusCache("")
	}
	if res.ReplayedMessages > 0 {
		s.broadcastSyncedMessages(msgRes.Inserted, msgRes.Updated, msgRes.TouchedBots, res.ReplayedMessages)
		for _, botID := range msgRes.TouchedBots {
			s.hub.BroadcastBotReadState(botID)
		}
		if mem := s.hub.Memory(); mem != nil {
			mem.TriggerEmbedBackfill()
		}
	}
	return res, nil
}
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
func replayCursorForSync(cur eventlog.HLC, hasCur bool, stats eventlog.ReconcileStats) eventlog.HLC {
	if !hasCur {
		return eventlog.HLC{}
	}
	if stats.Received == 0 {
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
func (s *HTTPServer) recordMeshSyncSnapshot(results []MeshSyncPeerResult, errMsg string) {
	if s == nil {
		return
	}
	now := time.Now().UTC()
	snap := &MeshSyncSnapshot{CompletedAt: now.Format(time.RFC3339), LastError: strings.TrimSpace(errMsg)}
	s.peerMeshMu.Lock()
	if s.meshPeerSyncMetrics == nil {
		s.meshPeerSyncMetrics = make(map[string]*meshPeerSyncState)
	}
	for _, r := range results {
		if r.Error == "" {
			snap.PeersSynced++
		}
		snap.EventsSent += r.EventsSent
		snap.EventsReceived += r.EventsReceived
		snap.ReplayedMessages += r.ReplayedMessages
		snap.ReplayedTaskEvents += r.ReplayedTaskEvents
		snap.ReplayedCompactionBlocks += r.ReplayedCompactionBlocks
		snap.MediaBlobsMaterialized += r.MediaBlobsMaterialized
		snap.MediaBlobsFetched += r.MediaBlobsFetched
		pid := strings.TrimSpace(r.PeerID)
		if pid == "" {
			continue
		}
		st, ok := s.meshPeerSyncMetrics[pid]
		if !ok {
			st = &meshPeerSyncState{firstAttemptAt: now}
			s.meshPeerSyncMetrics[pid] = st
		}
		if h := strings.TrimSpace(r.HostID); h != "" {
			st.hostID = h
		}
		st.lastAttemptAt = now
		st.eventsSent += r.EventsSent
		st.eventsReceived += r.EventsReceived
		st.rounds += r.Rounds
		if r.Error != "" {
			st.consecutiveFailures++
			st.lastError = r.Error
		} else {
			st.consecutiveFailures = 0
			st.lastSuccessAt = now
			st.lastError = ""
		}
	}
	s.lastMeshSync = snap
	s.peerMeshMu.Unlock()
}
func (s *HTTPServer) meshSyncSnapshot() *MeshSyncSnapshot {
	if s == nil {
		return nil
	}
	now := time.Now().UTC()
	s.peerMeshMu.Lock()
	defer s.peerMeshMu.Unlock()
	if s.lastMeshSync == nil && len(s.meshPeerSyncMetrics) == 0 {
		return nil
	}
	var cp MeshSyncSnapshot
	if s.lastMeshSync != nil {
		cp = *s.lastMeshSync
	}
	if len(s.meshPeerSyncMetrics) > 0 {
		peers := make([]MeshPeerSyncMetrics, 0, len(s.meshPeerSyncMetrics))
		for pid, st := range s.meshPeerSyncMetrics {
			m := MeshPeerSyncMetrics{
				PeerID:              pid,
				HostID:              st.hostID,
				LastError:           st.lastError,
				ConsecutiveFailures: st.consecutiveFailures,
				EventsSent:          st.eventsSent,
				EventsReceived:      st.eventsReceived,
				Rounds:              st.rounds,
			}
			if !st.lastSuccessAt.IsZero() {
				m.LastSuccessAt = st.lastSuccessAt.Format(time.RFC3339)
				if lag := now.Sub(st.lastSuccessAt).Milliseconds(); lag > 0 {
					m.SyncLagMs = lag
				}
			} else if !st.firstAttemptAt.IsZero() {
				if lag := now.Sub(st.firstAttemptAt).Milliseconds(); lag > 0 {
					m.SyncLagMs = lag
				}
			}
			if !st.lastAttemptAt.IsZero() {
				m.LastAttemptAt = st.lastAttemptAt.Format(time.RFC3339)
			}
			peers = append(peers, m)
		}
		sort.Slice(peers, func(i, j int) bool {
			return peers[i].PeerID < peers[j].PeerID
		})
		cp.Peers = peers
	}
	return &cp
}
func (s *HTTPServer) handleMeshSync(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil || s.hub.MeshNode() == nil || s.hub.MeshSync() == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "mesh runtime unavailable"})
		return
	}
	var body struct {
		PeerID string `json:"peerId"`
		Target string `json:"target"`
		HostID string `json:"hostId"`
	}
	if r.Body != nil {
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
			return
		}
	}
	mn := s.hub.MeshNode()
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	var (
		target   = strings.TrimSpace(body.Target)
		rawPeer  = strings.TrimSpace(body.PeerID)
		rawHost  = strings.TrimSpace(body.HostID)
		results  []MeshSyncPeerResult
		firstErr string
	)
	if target != "" {
		pid, err := mn.DialTarget(ctx, target)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error()})
			return
		}
		res, err := s.syncPeerViaMesh(ctx, rawHost, pid)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error()})
			return
		}
		results = append(results, res)
	} else if rawPeer != "" {
		pid, err := mesh.ParsePeerID(rawPeer)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		res, err := s.syncPeerViaMesh(ctx, rawHost, pid)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error()})
			return
		}
		results = append(results, res)
	} else if rawHost != "" {
		peerCfg, ok := s.findPeerHost(rawHost)
		if !ok {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "peer host not found"})
			return
		}
		pid, ok := s.resolvePeerMeshID(ctx, peerCfg)
		if !ok {
			writeJSON(w, http.StatusBadGateway, map[string]any{"error": "peer mesh endpoint unavailable"})
			return
		}
		res, err := s.syncPeerViaMesh(ctx, peerCfg.ID, pid)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error()})
			return
		}
		results = append(results, res)
	} else {
		connectedTargets := make(map[mesh.PeerID]string)
		for _, pid := range mn.ConnectedPeers() {
			if !pid.IsZero() {
				connectedTargets[pid] = ""
			}
		}
		var offlineResults []MeshSyncPeerResult
		seenOffline := make(map[mesh.PeerID]struct{})
		for _, p := range s.configuredPeerHosts() {
			pid, ok := s.resolveKnownPeerMeshID(p)
			if !ok || pid.IsZero() {
				continue
			}
			if _, online := connectedTargets[pid]; online {
				connectedTargets[pid] = p.ID
				continue
			}
			if _, dup := seenOffline[pid]; !dup {
				seenOffline[pid] = struct{}{}
				offlineResults = append(offlineResults, MeshSyncPeerResult{
					PeerID: pid.String(),
					HostID: strings.TrimSpace(p.ID),
					Error:  "peer offline",
				})
			}
		}
		ordered := make([]mesh.PeerID, 0, len(connectedTargets))
		for pid := range connectedTargets {
			ordered = append(ordered, pid)
		}
		sort.Slice(ordered, func(i, j int) bool {
			return ordered[i].String() < ordered[j].String()
		})
		results = make([]MeshSyncPeerResult, len(ordered))
		var (
			errMu sync.Mutex
			wg    sync.WaitGroup
		)
		for i, pid := range ordered {
			hostID := connectedTargets[pid]
			wg.Add(1)
			go func(idx int, peerID mesh.PeerID, hID string) {
				defer wg.Done()
				res, err := s.syncPeerViaMesh(ctx, hID, peerID)
				if err != nil {
					errMu.Lock()
					if firstErr == "" {
						firstErr = err.Error()
					}
					errMu.Unlock()
				}
				results[idx] = res
			}(i, pid, hostID)
		}
		wg.Wait()
		if len(offlineResults) > 0 {
			sort.Slice(offlineResults, func(i, j int) bool {
				return offlineResults[i].PeerID < offlineResults[j].PeerID
			})
			results = append(results, offlineResults...)
		}
		s.recordMeshSyncSnapshot(results, firstErr)
	}
	var totalTasks, totalFiles int
	for _, r := range results {
		totalTasks += r.ReplayedTaskEvents
		totalFiles += r.MediaBlobsMaterialized
	}
	if totalTasks > 0 || totalFiles > 0 {
		s.hub.BroadcastLocalSSE("sync_merged", "", map[string]any{"messagesSynced": 0, "filesSynced": totalFiles, "conflicts": 0})
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "results": results})
}
