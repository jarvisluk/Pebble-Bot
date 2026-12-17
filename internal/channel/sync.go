package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/protocol"
	"bot-hub/internal/state"
	"bot-hub/internal/syncer"
	"bot-hub/internal/tunnel"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"hash/fnv"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

var syncFileCopyBufPool = sync.Pool{
	New: func() any {
		b := make([]byte, 128*1024)
		return &b
	},
}

func (s *HTTPServer) enforcePeerSyncVersion(w http.ResponseWriter, r *http.Request) bool {
	if r == nil {
		return true
	}
	peerVer := strings.TrimSpace(r.Header.Get(protocol.HeaderVersion))
	if peerVer == "" {
		return true
	}
	if err := protocol.CheckPeerVersion(peerVer, protocol.MinPeerVersion); err != nil {
		writeJSON(w, http.StatusUpgradeRequired, protocol.WriteErrorPayload(err))
		return false
	}
	return true
}
func (s *HTTPServer) syncService() *syncer.Syncer {
	s.syncOnce.Do(func() {
		var cfg *config.HubConfig
		var store *state.Store
		if s.hub != nil {
			cfg = s.hub.Config()
			store = s.hub.Store()
		}
		if s.syncSvc = syncer.NewWithStore(cfg, store); s.hub != nil {
			s.syncSvc.SetApplyPortableFunc(s.hub.ApplyPortableBundle)
			s.syncSvc.SetExportPortableFunc(s.hub.ExportPortableBundle)
		}
	})
	return s.syncSvc
}

type syncStatusWithMesh struct {
	syncer.SyncStatus
	MeshSync *MeshSyncSnapshot `json:"meshSync,omitempty"`
}

func (s *HTTPServer) handleSyncStatus(w http.ResponseWriter, _ *http.Request) {
	if s.hub == nil || s.hub.Config() == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	writeJSON(w, http.StatusOK, syncStatusWithMesh{SyncStatus: s.syncService().Status(), MeshSync: s.meshSyncSnapshot()})
}
func portableContentHashSum(contentHash string) uint64 {
	h := fnv.New64a()
	_, _ = io.WriteString(h, "portable-ch:")
	_, _ = io.WriteString(h, contentHash)
	return h.Sum64()
}

func (s *HTTPServer) handleSyncPortableGet(w http.ResponseWriter, r *http.Request) {
	if !s.enforcePeerSyncVersion(w, r) {
		return
	}
	if s.hub == nil || s.hub.Config() == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	svc := s.syncService()
	snap, err := svc.ExportPortableCoalesced(s.hub.ExportPortableBundle)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	if snap.ETag != "" {
		w.Header().Set("ETag", snap.ETag)
		w.Header().Set("Cache-Control", "no-cache")
		if etagMatches(r.Header.Get("If-None-Match"), snap.ETag) {
			w.WriteHeader(http.StatusNotModified)
			return
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Length", strconv.Itoa(len(snap.JSONBytes)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(snap.JSONBytes)
}
func (s *HTTPServer) handleSyncPortablePost(w http.ResponseWriter, r *http.Request) {
	if !s.enforcePeerSyncVersion(w, r) {
		return
	}
	if s.hub == nil || s.hub.Config() == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	rawBody, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4<<20))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid portable bundle body"})
		return
	}
	h64 := fnv.New64a()
	_, _ = h64.Write(rawBody)
	payloadHash := h64.Sum64()
	if s.hub.IsUnchangedPortablePayloadHash(payloadHash) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "changed": false})
		return
	}
	var bundle config.PortableBundle
	if err := json.Unmarshal(rawBody, &bundle); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid portable bundle json"})
		return
	}
	var contentHashSum uint64
	if ch := strings.TrimSpace(bundle.ContentHash); ch != "" {
		contentHashSum = portableContentHashSum(ch)
		if s.hub.IsUnchangedPortablePayloadHash(contentHashSum) {
			s.hub.RecordAppliedPortablePayloadHash(payloadHash)
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "changed": false})
			return
		}
	}
	res, cfgSnap, err := s.hub.ApplyPortableBundleWithOptions(bundle, config.PortableApplyOptions{})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	s.hub.RecordAppliedPortablePayloadHash(payloadHash)
	if contentHashSum != 0 {
		s.hub.RecordAppliedPortablePayloadHash(contentHashSum)
	}
	if res.Changed && (len(res.Added) > 0 || len(res.Updated) > 0 || len(res.Deleted) > 0) {
		if err := syncer.RebuildWorkspaceGlue(cfgSnap); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
	}
	resp := map[string]any{"ok": true, "changed": res.Changed, "added": res.Added, "updated": res.Updated}
	if len(res.Deleted) > 0 {
		resp["deleted"] = res.Deleted
	}
	if len(res.SkippedBots) > 0 {
		resp["skippedBots"] = res.SkippedBots
	}
	if len(res.ProjectCollisions) > 0 {
		resp["projectCollisions"] = res.ProjectCollisions
	}
	writeJSON(w, http.StatusOK, resp)
}
func manifestETag(m *syncer.Manifest) string {
	return syncer.ComputeManifestETag(m)
}

func (s *HTTPServer) handleSyncManifest(w http.ResponseWriter, r *http.Request) {
	if !s.enforcePeerSyncVersion(w, r) {
		return
	}
	if s.hub == nil || s.hub.Config() == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	includeMedia := r.URL.Query().Get("media") == "1" || strings.EqualFold(r.URL.Query().Get("media"), "true")
	svc := s.syncService()
	snap, err := svc.BuildManifestSnapshotCoalesced(s.hub.Config().ProjectRoot, s.hub.Store(), includeMedia)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	w.Header().Set("ETag", snap.ETag)
	w.Header().Set("Cache-Control", "no-cache")
	if etagMatches(r.Header.Get("If-None-Match"), snap.ETag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	if acceptsGzip(r.Header.Get("Accept-Encoding")) {
		if gz, ok := snap.GzipJSONBytes(); ok {
			addVaryAcceptEncoding(w.Header())
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Content-Encoding", "gzip")
			w.Header().Set("Content-Length", strconv.Itoa(len(gz)))
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(gz)
			return
		}
	}
	raw, err := snap.JSONBytes()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Length", strconv.Itoa(len(raw)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(raw)
}
func (s *HTTPServer) handleSyncFileGet(w http.ResponseWriter, r *http.Request) {
	if !s.enforcePeerSyncVersion(w, r) {
		return
	}
	if s.hub == nil || s.hub.Config() == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	rel := strings.TrimSpace(r.URL.Query().Get("path"))
	svc := s.syncService()
	rc, entry, err := svc.OpenSyncedFile(s.hub.Config().ProjectRoot, rel, s.hub.Store())
	if err != nil {
		status := http.StatusNotFound
		if strings.Contains(err.Error(), "exceeds max sync size") {
			status = http.StatusRequestEntityTooLarge
		} else if strings.Contains(err.Error(), "not syncable") {
			status = http.StatusBadRequest
		}
		writeJSON(w, status, map[string]any{"error": err.Error()})
		return
	}
	defer rc.Close()
	if entry.Size > syncer.MaxSyncFileSize {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"error": "file exceeds max sync size"})
		return
	}
	if entry.SHA256 != "" {
		fileETag := `"` + entry.SHA256 + `"`
		w.Header().Set("ETag", fileETag)
		w.Header().Set("Cache-Control", "no-cache")
		if etagMatches(r.Header.Get("If-None-Match"), fileETag) {
			w.WriteHeader(http.StatusNotModified)
			return
		}
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.FormatInt(entry.Size, 10))
	w.Header().Set("X-Sync-SHA256", entry.SHA256)
	w.Header().Set("X-Sync-Mtime", strconv.FormatInt(entry.ModTimeUnix, 10))
	w.WriteHeader(http.StatusOK)
	bufPtr := syncFileCopyBufPool.Get().(*[]byte)
	_, _ = io.CopyBuffer(w, io.LimitReader(rc, entry.Size), *bufPtr)
	syncFileCopyBufPool.Put(bufPtr)
}
func (s *HTTPServer) handleSyncFilePut(w http.ResponseWriter, r *http.Request) {
	if !s.enforcePeerSyncVersion(w, r) {
		return
	}
	if s.hub == nil || s.hub.Config() == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	rel := strings.TrimSpace(r.URL.Query().Get("path"))
	if !syncer.ShouldSyncPath(rel) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "path is not syncable"})
		return
	}
	if err := syncer.CheckLocalFileOversized(s.hub.Config().ProjectRoot, rel); errors.Is(err, syncer.ErrLocalFileExceedsMaxSyncSize) {
		w.Header().Set("X-Pebble-Sync-Skip", "local_oversized")
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"error": err.Error(), "skip": "local_oversized"})
		return
	}
	host := strings.TrimSpace(r.URL.Query().Get("host"))
	deleted := r.URL.Query().Get("deleted") == "1" || strings.EqualFold(r.URL.Query().Get("deleted"), "true")
	mtimeSec := int64(0)
	if rawMtime := strings.TrimSpace(r.URL.Query().Get("mtime")); rawMtime != "" {
		if sec, err := strconv.ParseInt(rawMtime, 10, 64); err == nil && sec > 0 {
			mtimeSec = sec
		}
	}
	var (
		data      []byte
		actualSHA string
	)
	if !deleted {
		limited := http.MaxBytesReader(w, r.Body, syncer.MaxSyncFileSize+1)
		hasher := sha256.New()
		var buf bytes.Buffer
		if r.ContentLength > 0 && r.ContentLength <= syncer.MaxSyncFileSize {
			buf.Grow(int(r.ContentLength))
		}
		bufPtr := syncFileCopyBufPool.Get().(*[]byte)
		_, rErr := io.CopyBuffer(&buf, io.TeeReader(io.LimitReader(limited, syncer.MaxSyncFileSize+1), hasher), *bufPtr)
		syncFileCopyBufPool.Put(bufPtr)
		if rErr != nil {
			var maxErr *http.MaxBytesError
			if errors.As(rErr, &maxErr) {
				writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"error": "file exceeds max sync size"})
				return
			}
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": rErr.Error()})
			return
		}
		data = buf.Bytes()
		if len(data) > syncer.MaxSyncFileSize {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"error": "file exceeds max sync size"})
			return
		}
		actualSHA = hex.EncodeToString(hasher.Sum(nil))
	}
	sha := strings.TrimSpace(r.URL.Query().Get("sha256"))
	if !deleted {
		if sha != "" && !strings.EqualFold(sha, actualSHA) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "sha256 mismatch"})
			return
		}
		sha = actualSHA
	}
	entry := syncer.FileEntry{Path: rel, Size: int64(len(data)), ModTimeUnix: mtimeSec, SHA256: sha, Deleted: deleted, VC: syncer.ParseVectorClock(r.URL.Query().Get("vc")), UpdatedBy: host, UpdatedAt: time.Now().UTC().Format(time.RFC3339)}
	svc := s.syncService()
	applied, conflict, err := syncer.ApplyRemoteFileEntryVerified(
		s.hub.Config().ProjectRoot,
		svc.HostID(),
		s.hub.Store(),
		entry,
		data,
		actualSHA,
	)
	if err != nil {
		if errors.Is(err, syncer.ErrLocalFileExceedsMaxSyncSize) {
			w.Header().Set("X-Pebble-Sync-Skip", "local_oversized")
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"error": err.Error(), "skip": "local_oversized"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	if applied || conflict != "" {
		svc.InvalidateManifestCache()
	}
	if isSyncedMemoryFile(rel) {
		_ = s.hub.SyncMemoryFromDisk(r.Context())
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "path": rel, "conflictPath": conflict})
}

func isSyncedMemoryFile(rel string) bool {
	norm := strings.ToLower(strings.TrimPrefix(filepath.ToSlash(strings.TrimSpace(rel)), "/"))
	if !strings.HasSuffix(norm, ".md") && !strings.HasSuffix(norm, ".markdown") {
		return false
	}
	return strings.Contains(norm, "/memory/") || strings.HasPrefix(norm, "memory/")
}
func (s *HTTPServer) handleSyncGitCheckpoint(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil || s.hub.Config() == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	svc := s.syncService()
	res, err := svc.CheckpointPush(r.Context())
	svc.RecordCheckpoint(err == nil, err)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, res)
}
func (s *HTTPServer) handleSyncGitPull(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil || s.hub.Config() == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	res, err := s.syncService().CheckpointPull(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, res)
}
func (s *HTTPServer) handleSyncDeltaGet(w http.ResponseWriter, r *http.Request) {
	if !s.enforcePeerSyncVersion(w, r) {
		return
	}
	if s.hub == nil || s.hub.Store() == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "store unavailable"})
		return
	}
	var afterMsgID int64
	if raw := strings.TrimSpace(r.URL.Query().Get("afterMsgId")); raw != "" {
		if n, err := strconv.ParseInt(raw, 10, 64); err == nil && n > 0 {
			afterMsgID = n
		}
	}
	afterRunAt := strings.TrimSpace(r.URL.Query().Get("afterRunAt"))
	afterAckAt := strings.TrimSpace(r.URL.Query().Get("afterAckAt"))
	hasSessionParam := r.URL.Query().Has("afterSessionAt")
	afterSessionAt := strings.TrimSpace(r.URL.Query().Get("afterSessionAt"))
	excludeOrigin := strings.TrimSpace(r.URL.Query().Get("excludeOrigin"))
	limit := 1000
	if rawLim := strings.TrimSpace(r.URL.Query().Get("limit")); rawLim != "" {
		if n, err := strconv.Atoi(rawLim); err == nil && n > 0 && n <= 2000 {
			limit = n
		}
	}
	store := s.hub.Store()
	msgs, nextMsg, err := store.ExportMessagesSinceExcludingOrigin(afterMsgID, limit, excludeOrigin)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	runs, nextRun, err := store.ExportRoutineRunsSince(afterRunAt, limit)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	acks, nextAck, err := store.ExportRoutineErrorAcksSince(afterAckAt, limit)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	var (
		sessions    []state.SyncSessionRow
		nextSession string
	)
	if hasSessionParam || afterMsgID == 0 {
		if sessions, nextSession, err = store.ExportSessionsSince(afterSessionAt, limit); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
	}
	if len(msgs) > 0 {
		haveSess := make(map[string]bool, len(sessions))
		for _, sess := range sessions {
			haveSess[sess.ID] = true
		}
		var missingIDs []string
		for _, m := range msgs {
			if sid := strings.TrimSpace(m.SessionID); sid != "" && !haveSess[sid] {
				haveSess[sid] = true
				missingIDs = append(missingIDs, sid)
			}
		}
		if len(missingIDs) > 0 {
			if extra, serr := store.ExportSessionsByIDs(missingIDs); serr == nil && len(extra) > 0 {
				sessions = append(sessions, extra...)
			}
		}
	}
	writeJSON(w, http.StatusOK, state.SyncDelta{Messages: msgs, NextMsgCursor: nextMsg, RoutineRuns: runs, NextRunCursor: nextRun, RoutineErrorAcks: acks, NextAckCursor: nextAck, Sessions: sessions, NextSessionCursor: nextSession})
}
func (s *HTTPServer) handleSyncDeltaPost(w http.ResponseWriter, r *http.Request) {
	if !s.enforcePeerSyncVersion(w, r) {
		return
	}
	if s.hub == nil || s.hub.Store() == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "store unavailable"})
		return
	}
	var delta state.SyncDelta
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<20)).Decode(&delta); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid delta json"})
		return
	}
	store := s.hub.Store()
	sessIns, err := store.ImportSessions(delta.Sessions)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	msgRes, err := store.ImportMessagesDetailed(delta.Messages)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	msgIns := msgRes.Affected
	runIns, err := store.ImportRoutineRuns(delta.RoutineRuns)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	ackIns, err := store.ImportRoutineErrorAcks(delta.RoutineErrorAcks)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	if msgIns > 0 || runIns > 0 || sessIns > 0 || ackIns > 0 {
		s.hub.InvalidateBotStatusCache("")
	}
	if runIns > 0 || ackIns > 0 {
		seenBots := make(map[string]struct{})
		for _, r := range delta.RoutineRuns {
			if bid := strings.TrimSpace(r.BotID); bid != "" {
				seenBots[bid] = struct{}{}
			}
		}
		for _, a := range delta.RoutineErrorAcks {
			if bid := strings.TrimSpace(a.BotID); bid != "" {
				seenBots[bid] = struct{}{}
			}
		}
		for bid := range seenBots {
			s.hub.BroadcastEvent("routine_updated", bid, map[string]any{"botId": bid, "synced": true})
		}
	}
	if msgIns > 0 {
		s.broadcastSyncedMessages(msgRes.Inserted, msgRes.Updated, msgRes.TouchedBots, msgIns)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "messagesInserted": msgIns, "routineRunsInserted": runIns, "routineAcksSynced": ackIns, "sessionsSynced": sessIns})
}
func (s *HTTPServer) handleSyncPeerPull(w http.ResponseWriter, r *http.Request) {
	s.handleSyncPeer(w, r, true)
}
func (s *HTTPServer) handleSyncPeerPush(w http.ResponseWriter, r *http.Request) {
	s.handleSyncPeer(w, r, false)
}
func samePeerOrigin(a, b string) bool {
	a = strings.TrimRight(strings.TrimSpace(a), "/")
	if b = strings.TrimRight(strings.TrimSpace(b), "/"); a == "" || b == "" {
		return false
	}
	if strings.HasPrefix(strings.ToLower(a), "mesh://") || strings.HasPrefix(strings.ToLower(b), "mesh://") {
		if !strings.HasPrefix(strings.ToLower(a), "mesh://") || !strings.HasPrefix(strings.ToLower(b), "mesh://") {
			return false
		}
		linkA, _ := tunnel.ExtractTokenFromLink(a)
		linkB, _ := tunnel.ExtractTokenFromLink(b)
		return linkA != "" && linkA == linkB
	}
	if strings.HasPrefix(a, "tailcat://") || strings.HasPrefix(b, "tailcat://") {
		if !strings.HasPrefix(a, "tailcat://") || !strings.HasPrefix(b, "tailcat://") {
			return false
		}
		linkA, _ := tunnel.ExtractTokenFromLink(a)
		linkB, _ := tunnel.ExtractTokenFromLink(b)
		return linkA != "" && linkA == linkB
	}
	ua, errA := url.Parse(a)
	ub, errB := url.Parse(b)
	if errA != nil || errB != nil || ua.Scheme == "" || ub.Scheme == "" || ua.Host == "" || ub.Host == "" {
		return false
	}
	if !strings.EqualFold(ua.Scheme, ub.Scheme) {
		return false
	}
	normPort := func(u *url.URL) string {
		if p := u.Port(); p != "" {
			return p
		}
		if strings.EqualFold(u.Scheme, "https") {
			return "443"
		}
		return "80"
	}
	return strings.EqualFold(ua.Hostname(), ub.Hostname()) && normPort(ua) == normPort(ub)
}

type stripAuthTransport struct {
	base http.RoundTripper
}

func (t stripAuthTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	clone.Header.Del("Authorization")
	base := t.base
	if base == nil {
		base = http.DefaultTransport
	}
	return base.RoundTrip(clone)
}
func (s *HTTPServer) handleSyncPeer(w http.ResponseWriter, r *http.Request, pull bool) {
	if s.hub == nil || s.hub.Config() == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	var body struct {
		PeerURL   string `json:"peerUrl"`
		PeerToken string `json:"peerToken"`
	}
	_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<14)).Decode(&body)
	_, _, cfgPeerURL, cfgPeerToken := s.hub.ClusterSyncSnapshot()
	reqPeerURL := strings.TrimSpace(body.PeerURL)
	peerURL := reqPeerURL
	peerToken := strings.TrimSpace(body.PeerToken)
	if peerURL == "" {
		peerURL = strings.TrimSpace(cfgPeerURL)
	}
	if peerToken == "" && (reqPeerURL == "" || samePeerOrigin(reqPeerURL, cfgPeerURL)) {
		peerToken = cfgPeerToken
	}
	cli := &http.Client{Timeout: 30 * time.Second}
	var rawMeshLink string
	if lowerPeer := strings.ToLower(peerURL); strings.HasPrefix(lowerPeer, "mesh://") || strings.HasPrefix(lowerPeer, "tailcat://") || strings.HasPrefix(lowerPeer, "tailscale://") {
		if strings.HasPrefix(lowerPeer, "mesh://") {
			rawMeshLink = peerURL
		}
		dcli, dbase, dtok, cleanup, err := s.dialPeerHTTP(r.Context(), config.SyncPeerConfig{ID: "sync-peer", URL: peerURL, Token: peerToken}, 30*time.Second)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error()})
			return
		}
		defer cleanup()
		cli = dcli
		if peerURL = dbase; peerToken == "" {
			peerToken = dtok
		}
	}
	if peerToken == "" {
		cli.Transport = stripAuthTransport{base: cli.Transport}
	}
	var meshSyncRes MeshSyncPeerResult
	if rawMeshLink != "" && s.hub.MeshSync() != nil {
		cleanLink, _ := tunnel.ExtractTokenFromLink(rawMeshLink)
		cleanLink = strings.TrimRight(strings.TrimSpace(cleanLink), "/")
		if pid, addr, perr := tunnel.ParseMeshLink(cleanLink); perr == nil && pid != nil && !pid.IsZero() {
			if addr != "" && s.hub.MeshNode() != nil {
				s.hub.MeshNode().AddPeerHint(*pid, addr)
			}
			if mres, merr := s.syncPeerViaMesh(r.Context(), "mesh-peer", *pid); merr == nil {
				meshSyncRes = mres
			}
		}
	}
	svc := s.syncService()
	var (
		summary syncer.SyncSummary
		err     error
	)
	if pull {
		summary, err = svc.PullFromPeer(r.Context(), cli, peerURL, peerToken)
		if err == nil && summary.FilesSynced > 0 {
			_ = s.hub.SyncMemoryFromDisk(r.Context())
		}
	} else {
		summary, err = svc.PushToPeer(r.Context(), cli, peerURL, peerToken)
	}
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error()})
		return
	}
	summary.MessagesSynced += meshSyncRes.ReplayedMessages
	summary.FilesSynced += meshSyncRes.MediaBlobsMaterialized
	writeJSON(w, http.StatusOK, summary)
}
func (s *HTTPServer) mountWebDAVIfEnabled(mux *http.ServeMux) {
	if s.hub == nil || s.hub.Config() == nil {
		return
	}
	cfg := s.hub.Config()
	if !cfg.Sync.WebDAVEnabled() {
		return
	}
	prefix := cfg.Sync.WebDAV.EffectivePrefix()
	wsRoot := filepath.Join(cfg.ProjectRoot, "workspaces")
	dav := syncer.NewWebDAVHandlerWithPrefix(wsRoot, prefix, cfg.Sync.WebDAVReadOnly())
	mux.Handle(prefix+"/", http.StripPrefix(prefix, dav))
	mux.Handle(prefix, http.StripPrefix(prefix, dav))
}

const (
	defaultAutoSyncInterval = 60 * time.Second
	minAutoSyncInterval     = 10 * time.Second
)

func effectiveAutoSyncInterval(intervalSec int) time.Duration {
	if intervalSec <= 0 {
		return defaultAutoSyncInterval
	}
	d := time.Duration(intervalSec) * time.Second
	if d < minAutoSyncInterval {
		return minAutoSyncInterval
	}
	return d
}
func (s *HTTPServer) autoSyncInterval() time.Duration {
	s.autoSyncMu.Lock()
	override := s.autoSyncIntervalOverride
	s.autoSyncMu.Unlock()
	if override > 0 {
		return override
	}
	if s.hub == nil {
		return defaultAutoSyncInterval
	}
	_, intervalSec := s.hub.SyncAutoConfig()
	return effectiveAutoSyncInterval(intervalSec)
}
func (s *HTTPServer) ensureAutoSyncLoop() bool {
	if s.hub == nil {
		return false
	}
	if enabled, _ := s.hub.SyncAutoConfig(); !enabled || len(s.configuredPeerHosts()) == 0 {
		return false
	}
	ctx := s.serverBaseContext()
	if ctx.Err() != nil {
		return false
	}
	s.autoSyncMu.Lock()
	if s.autoSyncRunning {
		s.autoSyncMu.Unlock()
		return true
	}
	s.autoSyncRunning = true
	s.bgWG.Add(1)
	s.autoSyncMu.Unlock()
	go s.runAutoSyncLoop(ctx)
	return true
}
func (s *HTTPServer) runAutoSyncLoop(ctx context.Context) {
	defer func() {
		s.autoSyncMu.Lock()
		s.autoSyncRunning = false
		s.autoSyncMu.Unlock()
		s.bgWG.Done()
	}()
	if ctx == nil {
		return
	}
	for {
		interval := s.autoSyncInterval()
		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		if s.hub == nil {
			continue
		}
		if enabled, _ := s.hub.SyncAutoConfig(); !enabled || len(s.configuredPeerHosts()) == 0 {
			continue
		}
		s.runAutoSyncCycle(ctx)
	}
}
func (s *HTTPServer) runAutoSyncCycle(ctx context.Context) int {
	if ctx == nil || ctx.Err() != nil {
		return 0
	}
	if !s.autoSyncInFlight.CompareAndSwap(false, true) {
		return 0
	}
	defer s.autoSyncInFlight.Store(false)
	_, syncedPeers, _, _, _ := s.syncConfiguredPeers(ctx, "both")
	return syncedPeers
}

type statusCaptureWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusCaptureWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}
func (w *statusCaptureWriter) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(p)
}
func (w *statusCaptureWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}
func (s *HTTPServer) handleCreateBotWithMeta(w http.ResponseWriter, r *http.Request) {
	s.handleCreateBot(w, r)
}
func (s *HTTPServer) handleUpdateBotWithMeta(w http.ResponseWriter, r *http.Request) {
	s.handleUpdateBot(w, r)
}
func (s *HTTPServer) handleDeleteBotWithTombstone(w http.ResponseWriter, r *http.Request) {
	s.handleDeleteBot(w, r)
}
func (s *HTTPServer) handleRestoreTrashedBotWithMeta(w http.ResponseWriter, r *http.Request) {
	s.handleRestoreTrashedBot(w, r)
}
func (s *HTTPServer) handleCreateRoutineWithMeta(w http.ResponseWriter, r *http.Request) {
	s.handleCreateRoutine(w, r)
}
func (s *HTTPServer) handleUpdateRoutineWithMeta(w http.ResponseWriter, r *http.Request) {
	s.handleUpdateRoutine(w, r)
}
func (s *HTTPServer) handleDeleteRoutineWithTombstone(w http.ResponseWriter, r *http.Request) {
	s.handleDeleteRoutine(w, r)
}
