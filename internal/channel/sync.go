package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/protocol"
	"bot-hub/internal/state"
	"bot-hub/internal/syncer"
	"bot-hub/internal/tunnel"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/jarvisluk/pebble-kit/compat"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

var syncFileCopyBufPool = sync.Pool{
	New: func() any {
		b := make([]byte, 128*1024)
		return &b
	},
}

const maxPooledSyncFilePutBuf = 1 << 20

var syncFilePutBufPool = sync.Pool{
	New: func() any {
		return bytes.NewBuffer(make([]byte, 0, 8192))
	},
}

type syncFilePutResponse struct {
	OK           bool   `json:"ok"`
	Path         string `json:"path"`
	ConflictPath string `json:"conflictPath"`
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
		w.Header().Set(compat.HeaderCompatStatus, string(compat.StatusDegraded))
		// Sync read/write split: allow older peers to pull (GET/HEAD) so they can
		// receive remote bots and recover without leaving phantom starter bots, while
		// blocking writes (POST/PUT) to prevent LWW zero-value field overwrites.
		if r.Method == http.MethodGet || r.Method == http.MethodHead {
			return true
		}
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
			s.syncSvc.SetApplyPortableFunc(func(bundle config.PortableBundle) (bool, []string, []string, *config.HubConfig, error) {
				res, cfgSnap, err := s.hub.ApplyPortableBundleWithOptions(bundle, config.PortableApplyOptions{})
				if err == nil {
					if res.Changed {
						s.syncAuthDeviceTokensFromHub()
					}
					if res.Changed || res.MeshIDConverged {
						s.invalidatePortableExportCache()
					}
				}
				return res.Changed, res.Added, res.Updated, cfgSnap, err
			})
			s.syncSvc.SetExportPortableFunc(s.hub.ExportPortableBundle)
			s.syncSvc.SetSyncConfigFunc(s.hub.SyncConfigSnapshot)
			s.syncSvc.SetOnCacheWindowProfilesUpdatedFunc(func() {
				s.hub.InvalidateBotStatusCache("")
			})
			s.syncSvc.SetOnBotReadStatesUpdatedFunc(func(botIDs []string) {
				s.hub.InvalidateBotStatusCache("")
				for _, bid := range botIDs {
					s.hub.BroadcastBotReadState(bid)
				}
			})
			s.syncSvc.SetOnComposerPredictionsSynced(s.hub.NotifySyncedComposerPredictions)
			s.syncSvc.SetOnPinnedArtifactsUpdatedFunc(func(botIDs []string) {
				for _, bid := range botIDs {
					s.hub.BroadcastPinnedArtifacts(bid)
				}
			})
			s.syncSvc.SetOnConflictResolutionsSyncedFunc(func(resolved []state.SyncConflict) {
				if len(resolved) == 0 {
					return
				}
				s.fleetRuntime().InvalidateStatus()
				for _, cf := range resolved {
					s.hub.BroadcastEvent("sync_conflict_resolved", "", cf)
				}
				s.hub.SyncSystemAlerts()
			})
			s.syncSvc.SetOnFilesSyncedFunc(func(paths []string) {
				hasMemory := false
				for _, p := range paths {
					if isSyncedMemoryFile(p) {
						hasMemory = true
						break
					}
				}
				if hasMemory {
					baseCtx := s.serverBaseContext()
					if baseCtx.Err() == nil {
						syncCtx, cancel := context.WithTimeout(baseCtx, memoryDiskSyncTimeout)
						_ = s.hub.SyncMemoryFromDisk(syncCtx)
						cancel()
					}
				}
			})
			s.syncSvc.SetOnMessagesSyncedFunc(func(count int) {
				if count > 0 {
					if mem := s.hub.Memory(); mem != nil {
						mem.TriggerEmbedBackfill()
					}
				}
			})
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

const (
	portableExportFreshTTL = 5 * time.Second
	portableExportStaleTTL = 10 * time.Minute
	maxPortablePostBytes   = 4 << 20
	maxPooledPortableBuf   = 512 << 10
	maxSyncDeltaPostBytes  = 16 << 20
	maxPooledSyncDeltaBuf  = 512 << 10
	syncDeltaSlowLogThresh = 500 * time.Millisecond
)

var (
	portableUnchangedJSON       = []byte("{\"ok\":true,\"changed\":false}\n")
	portableUnchangedContentLen = strconv.Itoa(len(portableUnchangedJSON))
	portablePostBufPool         = sync.Pool{
		New: func() any { return bytes.NewBuffer(make([]byte, 0, 8192)) },
	}
	syncDeltaPostBufPool = sync.Pool{
		New: func() any { return bytes.NewBuffer(make([]byte, 0, 8192)) },
	}
	syncPortableBodyTimeout = 15 * time.Second
	syncLiveBodyTimeout     = 10 * time.Second
	syncVaultBodyTimeout    = 20 * time.Second
	syncFilePutBodyTimeout  = 30 * time.Second
	syncGetWriteTimeout     = 10 * time.Second
	gitInfoRefsWriteTimeout = 15 * time.Second
)

// setResponseWriteDeadline bounds response writes on non-streaming sync GET
// endpoints so stalled peer/mesh/Tailscale tunnels fail fast instead of piling
// up blocked goroutines for 20s-30s until the peer resets the connection.
// The returned cleanup resets the deadline so HTTP/1.1 keep-alive connections
// remain healthy.
func setResponseWriteDeadline(w http.ResponseWriter, timeout time.Duration) func() {
	if w == nil || timeout <= 0 {
		return func() {}
	}
	rc := http.NewResponseController(w)
	if err := rc.SetWriteDeadline(time.Now().Add(timeout)); err != nil {
		return func() {}
	}
	return func() {
		_ = rc.SetWriteDeadline(time.Time{})
	}
}

func syncGetWriteTimeoutFor(r *http.Request) time.Duration {
	if r == nil || r.Method != http.MethodGet || r.URL == nil {
		return 0
	}
	p := r.URL.Path
	switch p {
	case "/api/sync/manifest", "/api/sync/portable", "/api/sync/vault":
		return syncGetWriteTimeout
	default:
		if strings.HasPrefix(p, "/api/git/") && strings.HasSuffix(p, "/info/refs") {
			return gitInfoRefsWriteTimeout
		}
		return 0
	}
}

// withSyncGetWriteDeadline wraps gzip middleware so the write deadline stays
// active until gzipResponseWriter.close() finishes flushing buffered bytes to
// the underlying socket, then resets the deadline for keep-alive reuse.
func withSyncGetWriteDeadline(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if timeout := syncGetWriteTimeoutFor(r); timeout > 0 {
			defer setResponseWriteDeadline(w, timeout)()
		}
		next.ServeHTTP(w, r)
	})
}

// setBodyReadDeadline bounds request body reads on non-streaming endpoints so
// stalled peer/mesh/Tailscale uploads fail fast instead of hanging for minutes
// until OS TCP timeouts expire. The returned cleanup resets the deadline so
// HTTP/1.1 keep-alive connections remain healthy.
func setBodyReadDeadline(w http.ResponseWriter, timeout time.Duration) func() {
	if w == nil || timeout <= 0 {
		return func() {}
	}
	rc := http.NewResponseController(w)
	if err := rc.SetReadDeadline(time.Now().Add(timeout)); err != nil {
		return func() {}
	}
	return func() {
		_ = rc.SetReadDeadline(time.Time{})
	}
}

func isReadTimeoutErr(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, os.ErrDeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

type portableExportCacheEntry struct {
	snap          syncer.PortableExportSnapshot
	rawContentLen string
	freshUntil    time.Time
	staleUntil    time.Time

	gzipOnce       sync.Once
	gzipBytes      []byte
	gzipContentLen string
	gzipOK         bool
}

func newPortableExportCacheEntry(snap syncer.PortableExportSnapshot, now time.Time) *portableExportCacheEntry {
	return &portableExportCacheEntry{
		snap:          snap,
		rawContentLen: strconv.Itoa(len(snap.JSONBytes)),
		freshUntil:    now.Add(portableExportFreshTTL),
		staleUntil:    now.Add(portableExportFreshTTL + portableExportStaleTTL),
	}
}

func (e *portableExportCacheEntry) gzipPayload() ([]byte, string, bool) {
	if e == nil || len(e.snap.JSONBytes) < gzipMinBytes {
		return nil, "", false
	}
	e.gzipOnce.Do(func() {
		var buf bytes.Buffer
		buf.Grow(len(e.snap.JSONBytes) / 3)
		gz := gzipWriterPool.Get().(*gzip.Writer)
		gz.Reset(&buf)
		_, wErr := gz.Write(e.snap.JSONBytes)
		cErr := gz.Close()
		gz.Reset(io.Discard)
		gzipWriterPool.Put(gz)
		if wErr == nil && cErr == nil && buf.Len() > 0 && buf.Len() < len(e.snap.JSONBytes) {
			e.gzipBytes = buf.Bytes()
			e.gzipContentLen = strconv.Itoa(len(e.gzipBytes))
			e.gzipOK = true
		}
	})
	return e.gzipBytes, e.gzipContentLen, e.gzipOK
}

type portableExportFlight struct {
	done  chan struct{}
	entry *portableExportCacheEntry
	err   error
}

type portableExportCache struct {
	latest       atomic.Pointer[portableExportCacheEntry]
	bgRefreshing atomic.Bool
	mu           sync.RWMutex
	gen          uint64
	entry        *portableExportCacheEntry
	flight       *portableExportFlight
	prewarmBusy  bool
	prewarmAgain bool
}

func (s *HTTPServer) invalidatePortableExportCache() {
	if s == nil {
		return
	}
	s.portableCache.mu.Lock()
	s.portableCache.gen++
	s.portableCache.entry = nil
	s.portableCache.latest.Store(nil)
	s.portableCache.mu.Unlock()
	s.schedulePortablePrewarm()
}

// schedulePortablePrewarm triggers a coalesced background rebuild + gzip
// pre-compression of the portable bundle so GET /api/sync/portable hits a warm
// atomic snapshot instead of stalling on cold config clone/SQLite/JSON/gzip.
func (s *HTTPServer) schedulePortablePrewarm() {
	if s == nil || s.hub == nil || s.hub.Config() == nil {
		return
	}
	ctx := s.serverBaseContext()
	if ctx.Err() != nil {
		return
	}
	s.portableCache.mu.Lock()
	if s.portableCache.prewarmBusy {
		s.portableCache.prewarmAgain = true
		s.portableCache.mu.Unlock()
		return
	}
	s.portableCache.prewarmBusy = true
	s.portableCache.prewarmAgain = false
	s.portableCache.mu.Unlock()

	s.hub.GoBackground(func() {
		for {
			if ctx.Err() != nil {
				s.portableCache.mu.Lock()
				s.portableCache.prewarmBusy = false
				s.portableCache.prewarmAgain = false
				s.portableCache.mu.Unlock()
				return
			}
			s.portableCache.mu.RLock()
			startGen := s.portableCache.gen
			s.portableCache.mu.RUnlock()
			svc := s.syncService()
			if svc != nil && s.hub != nil && s.hub.Config() != nil {
				if snap, err := svc.ExportPortableCoalesced(s.hub.ExportPortableBundle); err == nil {
					ent := newPortableExportCacheEntry(snap, time.Now())
					_, _, _ = ent.gzipPayload()
					s.portableCache.mu.Lock()
					if s.portableCache.gen == startGen {
						s.portableCache.entry = ent
						s.portableCache.latest.Store(ent)
					}
					s.portableCache.mu.Unlock()
				}
			}
			s.portableCache.mu.Lock()
			if !s.portableCache.prewarmAgain || ctx.Err() != nil {
				s.portableCache.prewarmBusy = false
				s.portableCache.prewarmAgain = false
				s.portableCache.mu.Unlock()
				return
			}
			s.portableCache.prewarmAgain = false
			s.portableCache.mu.Unlock()
		}
	})
}

func (s *HTTPServer) refreshPortableExportAsync(startGen uint64) {
	if !s.portableCache.bgRefreshing.CompareAndSwap(false, true) {
		return
	}
	s.bgWG.Add(1)
	go func() {
		defer s.bgWG.Done()
		defer s.portableCache.bgRefreshing.Store(false)
		svc := s.syncService()
		snap, err := svc.ExportPortableCoalesced(s.hub.ExportPortableBundle)
		now := time.Now()
		if err == nil {
			ent := newPortableExportCacheEntry(snap, now)
			_, _, _ = ent.gzipPayload()
			s.portableCache.mu.Lock()
			if s.portableCache.gen == startGen {
				s.portableCache.entry = ent
				s.portableCache.latest.Store(ent)
			}
			s.portableCache.mu.Unlock()
		}
	}()
}

func (s *HTTPServer) getOrBuildPortableExport() (*portableExportCacheEntry, error) {
	return s.getOrBuildPortableExportContext(context.Background())
}

func (s *HTTPServer) getOrBuildPortableExportContext(ctx context.Context) (*portableExportCacheEntry, error) {
	now := time.Now()
	if entry := s.portableCache.latest.Load(); entry != nil {
		if now.Before(entry.freshUntil) {
			return entry, nil
		}
		if now.Before(entry.staleUntil) {
			if !s.portableCache.bgRefreshing.Load() {
				s.portableCache.mu.RLock()
				gen := s.portableCache.gen
				s.portableCache.mu.RUnlock()
				s.refreshPortableExportAsync(gen)
			}
			return entry, nil
		}
	}

	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}

	s.portableCache.mu.Lock()
	if s.portableCache.entry != nil {
		if now.Before(s.portableCache.entry.freshUntil) {
			ent := s.portableCache.entry
			s.portableCache.mu.Unlock()
			return ent, nil
		}
		if now.Before(s.portableCache.entry.staleUntil) {
			ent := s.portableCache.entry
			gen := s.portableCache.gen
			s.portableCache.mu.Unlock()
			s.refreshPortableExportAsync(gen)
			return ent, nil
		}
	}
	if fl := s.portableCache.flight; fl != nil {
		s.portableCache.mu.Unlock()
		return waitPortableExportFlight(ctx, fl)
	}
	startGen := s.portableCache.gen
	fl := &portableExportFlight{done: make(chan struct{})}
	s.portableCache.flight = fl
	s.portableCache.mu.Unlock()

	runFlight := func() {
		svc := s.syncService()
		snap, err := svc.ExportPortableCoalesced(s.hub.ExportPortableBundle)
		var built *portableExportCacheEntry
		if err == nil {
			built = newPortableExportCacheEntry(snap, time.Now())
		}
		fl.entry, fl.err = built, err

		s.portableCache.mu.Lock()
		if s.portableCache.flight == fl {
			s.portableCache.flight = nil
		}
		if err == nil && s.portableCache.gen == startGen {
			s.portableCache.entry = built
			s.portableCache.latest.Store(built)
		}
		s.portableCache.mu.Unlock()
		close(fl.done)
	}

	if ctx == nil || ctx.Done() == nil {
		runFlight()
		return fl.entry, fl.err
	}
	// Run the shared singleflight independently so one canceled request returns
	// promptly without aborting other waiters or leaving cache state stale.
	go runFlight()
	return waitPortableExportFlight(ctx, fl)
}

func waitPortableExportFlight(ctx context.Context, fl *portableExportFlight) (*portableExportCacheEntry, error) {
	if ctx == nil || ctx.Done() == nil {
		<-fl.done
		return fl.entry, fl.err
	}
	select {
	case <-fl.done:
		return fl.entry, fl.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

const (
	portableFNVOffset64 uint64 = 14695981039346656037
	portableFNVPrime64  uint64 = 1099511628211
)

func fnv64aBytes(b []byte) uint64 {
	h := portableFNVOffset64
	for _, c := range b {
		h ^= uint64(c)
		h *= portableFNVPrime64
	}
	return h
}

func portableContentHashSum(contentHash string) uint64 {
	h := portableFNVOffset64
	const prefix = "portable-ch:"
	for i := 0; i < len(prefix); i++ {
		h ^= uint64(prefix[i])
		h *= portableFNVPrime64
	}
	for i := 0; i < len(contentHash); i++ {
		h ^= uint64(contentHash[i])
		h *= portableFNVPrime64
	}
	return h
}

// scanJSONStringEnd advances past a JSON string starting right after the opening '"',
// returning the index of the closing '"' (or -1 if unterminated) and whether any escape was seen.
func scanJSONStringEnd(raw []byte, start int) (int, bool) {
	escaped := false
	i := start
	for i < len(raw) {
		q := bytes.IndexByte(raw[i:], '"')
		if q < 0 {
			return -1, escaped
		}
		end := i + q
		// Count consecutive backslashes immediately before raw[end].
		bs := 0
		for j := end - 1; j >= i && raw[j] == '\\'; j-- {
			bs++
		}
		if bs > 0 {
			escaped = true
			if bs&1 == 1 {
				// Quote is escaped; keep scanning after it.
				i = end + 1
				continue
			}
		}
		if !escaped && bytes.IndexByte(raw[start:end], '\\') >= 0 {
			escaped = true
		}
		return end, escaped
	}
	return -1, escaped
}

// extractTopLevelJSONStringField extracts a top-level string field from a JSON
// object without unmarshaling the full document.
func extractTopLevelJSONStringField(raw []byte, targetKey string) (string, bool) {
	n := len(raw)
	i := 0
	for i < n && (raw[i] == ' ' || raw[i] == '\t' || raw[i] == '\n' || raw[i] == '\r') {
		i++
	}
	if i >= n || raw[i] != '{' {
		return "", false
	}
	i++
	depth := 1
	for i < n && depth > 0 {
		for i < n && (raw[i] == ' ' || raw[i] == '\t' || raw[i] == '\n' || raw[i] == '\r' || raw[i] == ',') {
			i++
		}
		if i >= n {
			return "", false
		}
		c := raw[i]
		if c == '}' {
			depth--
			i++
			continue
		}
		if depth != 1 || c != '"' {
			return "", false
		}
		// Parse top-level key string using memchr-accelerated scan.
		keyStart := i + 1
		keyEnd, keyEscaped := scanJSONStringEnd(raw, keyStart)
		if keyEnd < 0 {
			return "", false
		}
		i = keyEnd + 1 // past closing '"'
		keyMatch := !keyEscaped && keyEnd-keyStart == len(targetKey) && string(raw[keyStart:keyEnd]) == targetKey

		for i < n && (raw[i] == ' ' || raw[i] == '\t' || raw[i] == '\n' || raw[i] == '\r') {
			i++
		}
		if i >= n || raw[i] != ':' {
			return "", false
		}
		i++
		for i < n && (raw[i] == ' ' || raw[i] == '\t' || raw[i] == '\n' || raw[i] == '\r') {
			i++
		}
		if i >= n {
			return "", false
		}
		vc := raw[i]
		if vc == '"' {
			valStart := i + 1
			valEnd, valEscaped := scanJSONStringEnd(raw, valStart)
			if valEnd < 0 {
				return "", false
			}
			i = valEnd + 1 // past closing '"'
			if keyMatch {
				if !valEscaped {
					return string(raw[valStart:valEnd]), true
				}
				var decoded string
				if err := json.Unmarshal(raw[valStart-1:valEnd+1], &decoded); err == nil {
					return decoded, true
				}
				return "", false
			}
			continue
		}
		if keyMatch {
			return "", false
		}
		// Skip non-string value (object, array, number, bool, null).
		if vc == '{' || vc == '[' {
			subDepth := 1
			i++
			for i < n && subDepth > 0 {
				switch raw[i] {
				case '"':
					end, _ := scanJSONStringEnd(raw, i+1)
					if end < 0 {
						return "", false
					}
					i = end + 1
				case '{', '[':
					subDepth++
					i++
				case '}', ']':
					subDepth--
					i++
				default:
					i++
				}
			}
		} else {
			for i < n && raw[i] != ',' && raw[i] != '}' && raw[i] != ' ' && raw[i] != '\t' && raw[i] != '\n' && raw[i] != '\r' {
				i++
			}
		}
	}
	return "", false
}

func (s *HTTPServer) handleSyncPortableGet(w http.ResponseWriter, r *http.Request) {
	if !s.enforcePeerSyncVersion(w, r) {
		return
	}
	if s.hub == nil || s.hub.Config() == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	entry, err := s.getOrBuildPortableExportContext(r.Context())
	if err != nil {
		if r.Context().Err() != nil {
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	snap := entry.snap
	h := w.Header()
	if snap.ETag != "" {
		h.Set("ETag", snap.ETag)
		h.Set("Cache-Control", "no-cache")
		if etagMatches(r.Header.Get("If-None-Match"), snap.ETag) {
			w.WriteHeader(http.StatusNotModified)
			return
		}
	}
	if acceptsGzip(r.Header.Get("Accept-Encoding")) {
		if gz, gzLen, ok := entry.gzipPayload(); ok {
			addVaryAcceptEncoding(h)
			h.Set("Content-Type", "application/json")
			h.Set("Content-Encoding", "gzip")
			h.Set("Content-Length", gzLen)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(gz)
			return
		}
	}
	h.Set("Content-Type", "application/json")
	h.Set("Content-Length", entry.rawContentLen)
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
	buf := portablePostBufPool.Get().(*bytes.Buffer)
	buf.Reset()
	defer func() {
		if buf.Cap() <= maxPooledPortableBuf {
			buf.Reset()
			portablePostBufPool.Put(buf)
		}
	}()
	if r.ContentLength > 0 && r.ContentLength <= maxPortablePostBytes {
		buf.Grow(int(r.ContentLength))
	}
	clearDeadline := setBodyReadDeadline(w, syncPortableBodyTimeout)
	_, readErr := buf.ReadFrom(http.MaxBytesReader(w, r.Body, maxPortablePostBytes))
	if readErr != nil {
		w.Header().Set("Connection", "close")
		if isReadTimeoutErr(readErr) {
			writeJSON(w, http.StatusRequestTimeout, map[string]any{"error": "portable bundle body read timeout"})
			return
		}
		clearDeadline()
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid portable bundle body"})
		return
	}
	clearDeadline()
	rawBody := buf.Bytes()
	payloadHash := fnv64aBytes(rawBody)
	if s.hub.IsUnchangedPortablePayloadHash(payloadHash) {
		h := w.Header()
		h.Set("Content-Type", "application/json; charset=utf-8")
		h.Set("Content-Length", portableUnchangedContentLen)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(portableUnchangedJSON)
		return
	}
	var contentHashSum uint64
	if rawCH, ok := extractTopLevelJSONStringField(rawBody, "contentHash"); ok {
		if ch := strings.TrimSpace(rawCH); ch != "" {
			contentHashSum = portableContentHashSum(ch)
			if s.hub.IsUnchangedPortablePayloadHash(contentHashSum) && json.Valid(rawBody) {
				s.hub.RecordAppliedPortablePayloadHash(payloadHash)
				h := w.Header()
				h.Set("Content-Type", "application/json; charset=utf-8")
				h.Set("Content-Length", portableUnchangedContentLen)
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write(portableUnchangedJSON)
				return
			}
		}
	}
	var bundle config.PortableBundle
	if err := json.Unmarshal(rawBody, &bundle); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid portable bundle json"})
		return
	}
	if contentHashSum == 0 {
		if ch := strings.TrimSpace(bundle.ContentHash); ch != "" {
			contentHashSum = portableContentHashSum(ch)
			if s.hub.IsUnchangedPortablePayloadHash(contentHashSum) {
				s.hub.RecordAppliedPortablePayloadHash(payloadHash)
				h := w.Header()
				h.Set("Content-Type", "application/json; charset=utf-8")
				h.Set("Content-Length", portableUnchangedContentLen)
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write(portableUnchangedJSON)
				return
			}
		}
	}
	res, cfgSnap, err := s.hub.ApplyPortableBundleWithOptions(bundle, config.PortableApplyOptions{})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	if res.Changed {
		s.syncAuthDeviceTokensFromHub()
	}
	if res.Changed || res.MeshIDConverged {
		s.invalidatePortableExportCache()
	}
	s.hub.RecordAppliedPortablePayloadHash(payloadHash)
	if contentHashSum != 0 {
		s.hub.RecordAppliedPortablePayloadHash(contentHashSum)
	}
	if res.Changed && res.NeedsWorkspaceGlue {
		if err := syncer.RebuildWorkspaceGlue(cfgSnap); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
	}
	if !res.Changed && len(res.Added) == 0 && len(res.Updated) == 0 && len(res.Deleted) == 0 && len(res.SkippedBots) == 0 && len(res.ProjectCollisions) == 0 {
		h := w.Header()
		h.Set("Content-Type", "application/json; charset=utf-8")
		h.Set("Content-Length", portableUnchangedContentLen)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(portableUnchangedJSON)
		return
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

const (
	defaultManifestPrewarmDebounce = 250 * time.Millisecond
	defaultMemoryDiskSyncDebounce  = 200 * time.Millisecond
	memoryDiskSyncTimeout          = 30 * time.Second
)

type manifestHTTPPayload struct {
	snap      *syncer.ManifestSnapshot
	rawBytes  []byte
	rawLenStr string
	gzBytes   []byte
	gzLenStr  string
}

type manifestServerState struct {
	mu              sync.Mutex
	prewarmTimer    *time.Timer
	prewarmDeadline time.Time
	prewarmBusy     bool
	prewarmAgain    bool
	prewarmRuns     atomic.Int64
	memSyncTimer    *time.Timer
	memSyncDeadline time.Time
	memSyncBusy     bool
	memSyncAgain    bool
	memSyncRuns     atomic.Int64
	withMedia       atomic.Pointer[manifestHTTPPayload]
	withoutMedia    atomic.Pointer[manifestHTTPPayload]
	gzStarted       sync.Map // map[*syncer.ManifestSnapshot]struct{}
}

func (st *manifestServerState) slot(includeMedia bool) *atomic.Pointer[manifestHTTPPayload] {
	if includeMedia {
		return &st.withMedia
	}
	return &st.withoutMedia
}

var manifestServerStates sync.Map // map[*HTTPServer]*manifestServerState

func (s *HTTPServer) syncManifestCacheState() *manifestServerState {
	if v, ok := manifestServerStates.Load(s); ok {
		return v.(*manifestServerState)
	}
	st := &manifestServerState{}
	actual, _ := manifestServerStates.LoadOrStore(s, st)
	return actual.(*manifestServerState)
}

func (s *HTTPServer) stopManifestPrewarmAndMemorySync() {
	if s == nil {
		return
	}
	v, ok := manifestServerStates.Load(s)
	if !ok {
		return
	}
	st := v.(*manifestServerState)
	st.mu.Lock()
	if st.prewarmTimer != nil {
		st.prewarmTimer.Stop()
		st.prewarmTimer = nil
	}
	st.prewarmDeadline = time.Time{}
	st.prewarmAgain = false
	if st.memSyncTimer != nil {
		st.memSyncTimer.Stop()
		st.memSyncTimer = nil
	}
	st.memSyncDeadline = time.Time{}
	st.memSyncAgain = false
	st.mu.Unlock()
}

// scheduleManifestPrewarmDebounced coalesces rapid file-sync bursts into a
// single background manifest rebuild + gzip prewarm after delay elapses with
// no further invalidations, using a single reusable timer under st.mu.
func (s *HTTPServer) scheduleManifestPrewarmDebounced(delay time.Duration) {
	if s == nil || s.hub == nil {
		return
	}
	cfg := s.hub.Config()
	if cfg == nil || strings.TrimSpace(cfg.ProjectRoot) == "" {
		return
	}
	ctx := s.serverBaseContext()
	if ctx.Err() != nil {
		return
	}
	if delay <= 0 {
		s.scheduleManifestPrewarm()
		return
	}
	deadline := time.Now().Add(delay)
	st := s.syncManifestCacheState()
	st.mu.Lock()
	st.prewarmDeadline = deadline
	if st.prewarmTimer != nil {
		if st.prewarmTimer.Stop() {
			st.prewarmTimer.Reset(delay)
			st.mu.Unlock()
			return
		}
	}
	st.prewarmTimer = time.AfterFunc(delay, func() {
		st.mu.Lock()
		if ctx.Err() != nil {
			st.prewarmTimer = nil
			st.prewarmDeadline = time.Time{}
			st.mu.Unlock()
			return
		}
		if rem := time.Until(st.prewarmDeadline); rem > 0 {
			if st.prewarmTimer != nil {
				st.prewarmTimer.Reset(rem)
			}
			st.mu.Unlock()
			return
		}
		st.prewarmTimer = nil
		st.prewarmDeadline = time.Time{}
		st.mu.Unlock()
		s.scheduleManifestPrewarm()
	})
	st.mu.Unlock()
}

// scheduleManifestPrewarm triggers an immediate coalesced background rebuild +
// gzip pre-compression of the sync manifest so GET /api/sync/manifest hits a
// warm in-memory snapshot instead of stalling on cold disk/SQLite walks under load.
func (s *HTTPServer) scheduleManifestPrewarm() {
	if s == nil || s.hub == nil {
		return
	}
	cfg := s.hub.Config()
	if cfg == nil || strings.TrimSpace(cfg.ProjectRoot) == "" {
		return
	}
	ctx := s.serverBaseContext()
	if ctx.Err() != nil {
		return
	}
	st := s.syncManifestCacheState()
	st.mu.Lock()
	if st.prewarmTimer != nil {
		st.prewarmTimer.Stop()
		st.prewarmTimer = nil
	}
	st.prewarmDeadline = time.Time{}
	if st.prewarmBusy {
		st.prewarmAgain = true
		st.mu.Unlock()
		return
	}
	st.prewarmBusy = true
	st.prewarmAgain = false
	st.mu.Unlock()

	s.hub.GoBackground(func() {
		for {
			if ctx.Err() != nil {
				st.mu.Lock()
				st.prewarmBusy = false
				st.prewarmAgain = false
				st.mu.Unlock()
				return
			}
			svc := s.syncService()
			curCfg := s.hub.Config()
			if svc != nil && curCfg != nil && strings.TrimSpace(curCfg.ProjectRoot) != "" {
				st.prewarmRuns.Add(1)
				if snap, err := svc.BuildManifestSnapshotCoalesced(curCfg.ProjectRoot, s.hub.Store(), true); err == nil && snap != nil {
					if gz, ok := snap.GzipJSONBytes(); ok && len(gz) > 0 {
						lenStr := strconv.Itoa(len(gz))
						slot := st.slot(true)
						cur := slot.Load()
						next := &manifestHTTPPayload{snap: snap, gzBytes: gz, gzLenStr: lenStr}
						if cur != nil && cur.snap == snap {
							next.rawBytes = cur.rawBytes
							next.rawLenStr = cur.rawLenStr
						}
						slot.Store(next)
					}
				}
			}
			st.mu.Lock()
			if !st.prewarmAgain || ctx.Err() != nil {
				st.prewarmBusy = false
				st.prewarmAgain = false
				st.mu.Unlock()
				return
			}
			st.prewarmAgain = false
			st.mu.Unlock()
		}
	})
}

// scheduleMemoryDiskSync coalesces memory markdown sync bursts onto a single
// debounced background worker so PUT /api/sync/file never blocks the HTTP sync
// stream or re-scans memory directories once per file.
func (s *HTTPServer) scheduleMemoryDiskSync(delay time.Duration) {
	if s == nil || s.hub == nil {
		return
	}
	ctx := s.serverBaseContext()
	if ctx.Err() != nil {
		return
	}
	if delay <= 0 {
		s.triggerMemoryDiskSync()
		return
	}
	deadline := time.Now().Add(delay)
	st := s.syncManifestCacheState()
	st.mu.Lock()
	st.memSyncDeadline = deadline
	if st.memSyncTimer != nil {
		if st.memSyncTimer.Stop() {
			st.memSyncTimer.Reset(delay)
			st.mu.Unlock()
			return
		}
	}
	st.memSyncTimer = time.AfterFunc(delay, func() {
		st.mu.Lock()
		if ctx.Err() != nil {
			st.memSyncTimer = nil
			st.memSyncDeadline = time.Time{}
			st.mu.Unlock()
			return
		}
		if rem := time.Until(st.memSyncDeadline); rem > 0 {
			if st.memSyncTimer != nil {
				st.memSyncTimer.Reset(rem)
			}
			st.mu.Unlock()
			return
		}
		st.memSyncTimer = nil
		st.memSyncDeadline = time.Time{}
		st.mu.Unlock()
		s.triggerMemoryDiskSync()
	})
	st.mu.Unlock()
}

func (s *HTTPServer) triggerMemoryDiskSync() {
	if s == nil || s.hub == nil {
		return
	}
	ctx := s.serverBaseContext()
	if ctx.Err() != nil {
		return
	}
	st := s.syncManifestCacheState()
	st.mu.Lock()
	if st.memSyncBusy {
		st.memSyncAgain = true
		st.mu.Unlock()
		return
	}
	st.memSyncBusy = true
	st.memSyncAgain = false
	st.mu.Unlock()

	s.bgWG.Add(1)
	go func() {
		defer s.bgWG.Done()
		for {
			if ctx.Err() != nil {
				st.mu.Lock()
				st.memSyncBusy = false
				st.memSyncAgain = false
				st.mu.Unlock()
				return
			}
			st.memSyncRuns.Add(1)
			syncCtx, cancel := context.WithTimeout(ctx, memoryDiskSyncTimeout)
			_ = s.hub.SyncMemoryFromDisk(syncCtx)
			cancel()
			st.mu.Lock()
			if !st.memSyncAgain || ctx.Err() != nil {
				st.memSyncBusy = false
				st.memSyncAgain = false
				st.mu.Unlock()
				return
			}
			st.memSyncAgain = false
			st.mu.Unlock()
		}
	}()
}

func (s *HTTPServer) handleSyncManifest(w http.ResponseWriter, r *http.Request) {
	if !s.enforcePeerSyncVersion(w, r) {
		return
	}
	if s.hub == nil || s.hub.Config() == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	mediaParam := queryParamFast(r.URL.RawQuery, "media")
	includeMedia := mediaParam == "1" || strings.EqualFold(mediaParam, "true")
	svc := s.syncService()
	snap, err := svc.BuildManifestSnapshotCoalesced(s.hub.Config().ProjectRoot, s.hub.Store(), includeMedia)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	h := w.Header()
	h.Set("ETag", snap.ETag)
	h.Set("Cache-Control", "no-cache")
	if etagMatches(r.Header.Get("If-None-Match"), snap.ETag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	st := s.syncManifestCacheState()
	slot := st.slot(includeMedia)
	cached := slot.Load()
	if acceptsGzip(r.Header.Get("Accept-Encoding")) {
		var gz []byte
		var gzLenStr string
		if cached != nil && cached.snap == snap && len(cached.gzBytes) > 0 {
			gz = cached.gzBytes
			gzLenStr = cached.gzLenStr
		} else if compressed, ok := snap.GzipJSONBytes(); ok {
			gz = compressed
			gzLenStr = strconv.Itoa(len(gz))
			next := &manifestHTTPPayload{snap: snap, gzBytes: gz, gzLenStr: gzLenStr}
			if cached != nil && cached.snap == snap {
				next.rawBytes = cached.rawBytes
				next.rawLenStr = cached.rawLenStr
			}
			slot.Store(next)
		}
		if len(gz) > 0 {
			addVaryAcceptEncoding(h)
			h.Set("Content-Type", "application/json")
			h.Set("Content-Encoding", "gzip")
			h.Set("Content-Length", gzLenStr)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(gz)
			return
		}
	}
	var raw []byte
	var rawLenStr string
	if cached != nil && cached.snap == snap && len(cached.rawBytes) > 0 {
		raw = cached.rawBytes
		rawLenStr = cached.rawLenStr
	} else {
		raw, err = snap.JSONBytes()
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		rawLenStr = strconv.Itoa(len(raw))
		next := &manifestHTTPPayload{snap: snap, rawBytes: raw, rawLenStr: rawLenStr}
		if cached != nil && cached.snap == snap {
			next.gzBytes = cached.gzBytes
			next.gzLenStr = cached.gzLenStr
		}
		slot.Store(next)
		if len(next.gzBytes) == 0 {
			if _, loaded := st.gzStarted.LoadOrStore(snap, struct{}{}); !loaded {
				go func(target *syncer.ManifestSnapshot, targetSlot *atomic.Pointer[manifestHTTPPayload]) {
					defer st.gzStarted.Delete(target)
					if compressed, ok := target.GzipJSONBytes(); ok {
						lenStr := strconv.Itoa(len(compressed))
						cur := targetSlot.Load()
						if cur != nil && cur.snap == target {
							targetSlot.Store(&manifestHTTPPayload{
								snap:      target,
								rawBytes:  cur.rawBytes,
								rawLenStr: cur.rawLenStr,
								gzBytes:   compressed,
								gzLenStr:  lenStr,
							})
						}
					}
				}(snap, slot)
			}
		}
	}
	h.Set("Content-Type", "application/json")
	h.Set("Content-Length", rawLenStr)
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
	rel := strings.TrimSpace(queryParamFast(r.URL.RawQuery, "path"))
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
	rel := strings.TrimSpace(queryParamFast(r.URL.RawQuery, "path"))
	if !syncer.ShouldSyncPath(rel) {
		if syncer.IsPebbleManagedWorkspacePath(rel) {
			// Legacy peers running older binaries may still list newly excluded
			// Pebble-managed builtin skill/rule paths in their manifests and push
			// them during rolling upgrades. Return 413 + X-Pebble-Sync-Skip before
			// reading the body so older peers treat it as a non-fatal skip and
			// cache it (0 repeated PUTs on subsequent rounds) instead of aborting
			// the entire PushToPeer cycle.
			w.Header().Set("X-Pebble-Sync-Skip", "managed_path")
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{
				"error": "path is locally managed by pebble",
				"skip":  "managed_path",
			})
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "path is not syncable"})
		return
	}
	if err := syncer.CheckLocalFileOversized(s.hub.Config().ProjectRoot, rel); errors.Is(err, syncer.ErrLocalFileExceedsMaxSyncSize) {
		w.Header().Set("X-Pebble-Sync-Skip", "local_oversized")
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"error": err.Error(), "skip": "local_oversized"})
		return
	}
	rawQ := r.URL.RawQuery
	host := strings.TrimSpace(queryParamFast(rawQ, "host"))
	delParam := queryParamFast(rawQ, "deleted")
	deleted := delParam == "1" || strings.EqualFold(delParam, "true")
	mtimeSec := int64(0)
	if rawMtime := strings.TrimSpace(queryParamFast(rawQ, "mtime")); rawMtime != "" {
		if sec, err := strconv.ParseInt(rawMtime, 10, 64); err == nil && sec > 0 {
			mtimeSec = sec
		}
	}
	var (
		data      []byte
		actualSHA string
		putBuf    *bytes.Buffer
	)
	if !deleted {
		limited := http.MaxBytesReader(w, r.Body, syncer.MaxSyncFileSize+1)
		putBuf = syncFilePutBufPool.Get().(*bytes.Buffer)
		putBuf.Reset()
		defer func() {
			if putBuf != nil && putBuf.Cap() <= maxPooledSyncFilePutBuf {
				putBuf.Reset()
				syncFilePutBufPool.Put(putBuf)
			}
		}()
		if r.ContentLength > 0 && r.ContentLength <= syncer.MaxSyncFileSize {
			putBuf.Grow(int(r.ContentLength))
		}
		clearDeadline := setBodyReadDeadline(w, syncFilePutBodyTimeout)
		bufPtr := syncFileCopyBufPool.Get().(*[]byte)
		_, rErr := io.CopyBuffer(putBuf, limited, *bufPtr)
		syncFileCopyBufPool.Put(bufPtr)
		if rErr != nil {
			w.Header().Set("Connection", "close")
			var maxErr *http.MaxBytesError
			if errors.As(rErr, &maxErr) {
				clearDeadline()
				writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"error": "file exceeds max sync size"})
				return
			}
			if isReadTimeoutErr(rErr) {
				writeJSON(w, http.StatusRequestTimeout, map[string]any{"error": "sync file body read timeout"})
				return
			}
			clearDeadline()
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": rErr.Error()})
			return
		}
		clearDeadline()
		data = putBuf.Bytes()
		if len(data) > syncer.MaxSyncFileSize {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"error": "file exceeds max sync size"})
			return
		}
		sum := sha256.Sum256(data)
		var hexBuf [sha256.Size * 2]byte
		hex.Encode(hexBuf[:], sum[:])
		actualSHA = string(hexBuf[:])
	}
	sha := strings.TrimSpace(queryParamFast(rawQ, "sha256"))
	if !deleted {
		if sha != "" && !strings.EqualFold(sha, actualSHA) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "sha256 mismatch"})
			return
		}
		sha = actualSHA
	}
	rawVC := queryParamFast(rawQ, "vc")
	entry := syncer.FileEntry{Path: rel, Size: int64(len(data)), ModTimeUnix: mtimeSec, SHA256: sha, Deleted: deleted, VC: syncer.ParseVectorClock(rawVC), UpdatedBy: host, UpdatedAt: time.Now().UTC().Format(time.RFC3339)}
	svc := s.syncService()
	applied, conflict, err := svc.ApplyRemoteFileEntryVerified(
		s.hub.Config().ProjectRoot,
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
		patched := false
		if conflict == "" && s.hub.Store() != nil {
			if rec, ok, gErr := s.hub.Store().GetSyncFile(rel); gErr == nil && ok {
				var patchedVC syncer.VectorClock
				if rawVC != "" && rec.VCJSON == rawVC {
					patchedVC = entry.VC
				} else if rec.VCJSON != "" && rec.VCJSON != "{}" {
					patchedVC = syncer.ParseVectorClock(rec.VCJSON)
				}
				patchedEntry := syncer.FileEntry{
					Path:        rec.Path,
					Size:        rec.Size,
					ModTimeUnix: rec.MTimeUnix,
					SHA256:      rec.SHA256,
					Deleted:     rec.Deleted,
					VC:          patchedVC,
					UpdatedBy:   rec.UpdatedBy,
					UpdatedAt:   rec.UpdatedAt,
				}
				patched = svc.PatchManifestEntry(s.hub.Config().ProjectRoot, patchedEntry)
			}
		}
		if !patched {
			svc.InvalidateManifestCache()
			s.scheduleManifestPrewarmDebounced(defaultManifestPrewarmDebounce)
		}
		if isSyncedMemoryFile(rel) {
			s.scheduleMemoryDiskSync(defaultMemoryDiskSyncDebounce)
		}
	}
	writeJSON(w, http.StatusOK, syncFilePutResponse{OK: true, Path: rel, ConflictPath: conflict})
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
	rawQ := r.URL.RawQuery
	var (
		afterMsgID        int64
		afterRunAt        string
		afterAckAt        string
		afterSessionAt    string
		hasSessionParam   bool
		afterTelemetryAt  string
		hasTelemetryParam bool
		afterReadStateAt  string
		hasReadStateParam bool
		afterPredAt        string
		hasPredParam       bool
		afterPinnedAt      string
		hasPinnedParam     bool
		afterCompactionAt  string
		hasCompactionParam bool
		afterWatchStateAt   string
		hasWatchStateParam  bool
		afterConflictResAt  string
		hasConflictResParam bool
		excludeOrigin       string
		skipMessages        bool
	)
	limit := 1000
	if rawQ != "" {
		if raw := strings.TrimSpace(queryParamFast(rawQ, "skipMessages")); raw == "1" || strings.EqualFold(raw, "true") {
			skipMessages = true
		}
		if !skipMessages {
			if raw := strings.TrimSpace(queryParamFast(rawQ, "afterMsgId")); raw != "" {
				if n, err := strconv.ParseInt(raw, 10, 64); err == nil && n > 0 {
					afterMsgID = n
				}
			}
		}
		afterRunAt = strings.TrimSpace(queryParamFast(rawQ, "afterRunAt"))
		afterAckAt = strings.TrimSpace(queryParamFast(rawQ, "afterAckAt"))
		var rawSessionAt string
		rawSessionAt, hasSessionParam = queryParamFastOK(rawQ, "afterSessionAt")
		afterSessionAt = strings.TrimSpace(rawSessionAt)
		var rawTelemetryAt string
		rawTelemetryAt, hasTelemetryParam = queryParamFastOK(rawQ, "afterTelemetryAt")
		afterTelemetryAt = strings.TrimSpace(rawTelemetryAt)
		var rawReadStateAt string
		rawReadStateAt, hasReadStateParam = queryParamFastOK(rawQ, "afterReadStateAt")
		afterReadStateAt = strings.TrimSpace(rawReadStateAt)
		var rawPredAt string
		rawPredAt, hasPredParam = queryParamFastOK(rawQ, "afterPredAt")
		afterPredAt = strings.TrimSpace(rawPredAt)
		var rawPinnedAt string
		rawPinnedAt, hasPinnedParam = queryParamFastOK(rawQ, "afterPinnedArtifactAt")
		afterPinnedAt = strings.TrimSpace(rawPinnedAt)
		var rawCompAt string
		rawCompAt, hasCompactionParam = queryParamFastOK(rawQ, "afterCompactionBlockAt")
		afterCompactionAt = strings.TrimSpace(rawCompAt)
		var rawWatchStateAt string
		rawWatchStateAt, hasWatchStateParam = queryParamFastOK(rawQ, "afterWatchStateAt")
		afterWatchStateAt = strings.TrimSpace(rawWatchStateAt)
		var rawConflictResAt string
		rawConflictResAt, hasConflictResParam = queryParamFastOK(rawQ, "afterConflictResAt")
		afterConflictResAt = strings.TrimSpace(rawConflictResAt)
		excludeOrigin = strings.TrimSpace(queryParamFast(rawQ, "excludeOrigin"))
		if rawLim := strings.TrimSpace(queryParamFast(rawQ, "limit")); rawLim != "" {
			if n, err := strconv.Atoi(rawLim); err == nil && n > 0 && n <= 2000 {
				limit = n
			}
		}
	}
	store := s.hub.Store()
	var (
		msgs    []state.SyncMessageRow
		nextMsg int64
		err     error
	)
	if !skipMessages {
		msgs, nextMsg, err = store.ExportMessagesSinceExcludingOrigin(afterMsgID, limit, excludeOrigin)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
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
		haveSess := make(map[string]struct{}, len(sessions))
		for _, sess := range sessions {
			haveSess[sess.ID] = struct{}{}
		}
		var missingIDs []string
		for _, m := range msgs {
			if sid := strings.TrimSpace(m.SessionID); sid != "" {
				if _, ok := haveSess[sid]; !ok {
					haveSess[sid] = struct{}{}
					missingIDs = append(missingIDs, sid)
				}
			}
		}
		if len(missingIDs) > 0 {
			if extra, serr := store.ExportSessionsByIDs(missingIDs); serr == nil && len(extra) > 0 {
				sessions = append(sessions, extra...)
			}
		}
	}
	var (
		turnTelemetry []state.TurnTelemetryRow
		nextTelemetry string
	)
	if hasTelemetryParam {
		if turnTelemetry, nextTelemetry, err = store.ExportTurnTelemetrySinceExcludingOrigin(afterTelemetryAt, limit, excludeOrigin); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
	}
	var (
		botReadStates []state.BotReadState
		nextReadState string
	)
	if hasReadStateParam {
		if botReadStates, nextReadState, err = store.ExportBotReadStatesSinceExcludingOrigin(afterReadStateAt, limit, excludeOrigin); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
	}
	var (
		composerPreds    []state.ComposerPredictionRecord
		nextPred         string
		pinnedArtifacts  []state.PinnedArtifact
		nextPinned       string
		compactionBlocks []state.CompactionBlock
		nextCompaction   string
	)
	if hasPredParam || afterMsgID == 0 {
		if composerPreds, nextPred, err = store.ExportComposerPredictionsSinceExcludingOrigin(afterPredAt, limit, excludeOrigin); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
	}
	if hasPinnedParam {
		if pinnedArtifacts, nextPinned, err = store.ExportPinnedArtifactsSinceExcludingOrigin(afterPinnedAt, limit, excludeOrigin); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
	}
	if hasCompactionParam {
		if compactionBlocks, nextCompaction, err = store.ExportCompactionBlocksSince(afterCompactionAt, limit); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
	}
	var (
		watchStates    []state.RoutineWatchState
		nextWatchState string
	)
	if hasWatchStateParam {
		if watchStates, nextWatchState, err = store.ExportRoutineWatchStatesSince(afterWatchStateAt, limit); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
	}
	var (
		conflictResolutions []state.SyncConflictResolution
		nextConflictRes     string
	)
	if hasConflictResParam {
		if conflictResolutions, nextConflictRes, err = store.ExportSyncConflictResolutionsSinceExcludingOrigin(afterConflictResAt, limit, excludeOrigin); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
	}
	writeJSON(w, http.StatusOK, state.SyncDelta{
		Messages:                  msgs,
		NextMsgCursor:             nextMsg,
		RoutineRuns:               runs,
		NextRunCursor:             nextRun,
		RoutineErrorAcks:          acks,
		NextAckCursor:             nextAck,
		RoutineWatchStates:        watchStates,
		NextWatchStateCursor:      nextWatchState,
		Sessions:                  sessions,
		NextSessionCursor:         nextSession,
		TurnTelemetry:             turnTelemetry,
		NextTelemetryCursor:       nextTelemetry,
		BotReadStates:             botReadStates,
		NextReadStateCursor:       nextReadState,
		ComposerPredictions:       composerPreds,
		NextComposerPredCursor:    nextPred,
		PinnedArtifacts:           pinnedArtifacts,
		NextPinnedArtifactCursor:  nextPinned,
		CompactionBlocks:          compactionBlocks,
		NextCompactionBlockCursor: nextCompaction,
		ConflictResolutions:       conflictResolutions,
		NextConflictResCursor:     nextConflictRes,
	})
}
func (s *HTTPServer) handleSyncDeltaPost(w http.ResponseWriter, r *http.Request) {
	if !s.enforcePeerSyncVersion(w, r) {
		return
	}
	if s.hub == nil || s.hub.Store() == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "store unavailable"})
		return
	}
	deltaStart := time.Now()
	buf := syncDeltaPostBufPool.Get().(*bytes.Buffer)
	buf.Reset()
	defer func() {
		if buf.Cap() <= maxPooledSyncDeltaBuf {
			buf.Reset()
			syncDeltaPostBufPool.Put(buf)
		}
	}()
	if r.ContentLength > 0 && r.ContentLength <= maxSyncDeltaPostBytes {
		buf.Grow(int(r.ContentLength))
	}
	if _, rErr := buf.ReadFrom(http.MaxBytesReader(w, r.Body, maxSyncDeltaPostBytes)); rErr != nil {
		s.logDiag("warn", "sync", "delta_post_read_error", map[string]string{"err": rErr.Error()})
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid delta json"})
		return
	}
	var delta state.SyncDelta
	if err := json.Unmarshal(buf.Bytes(), &delta); err != nil {
		s.logDiag("warn", "sync", "delta_post_decode_error", map[string]string{"err": err.Error()})
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid delta json"})
		return
	}
	store := s.hub.Store()
	deltaRes, err := store.ImportSyncDelta(delta)
	if err != nil {
		s.logDiag("error", "sync", "delta_post_import_error", map[string]string{"err": err.Error(), "elapsedMs": strconv.FormatInt(time.Since(deltaStart).Milliseconds(), 10)})
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	if elapsed := time.Since(deltaStart); elapsed >= syncDeltaSlowLogThresh {
		s.logDiag("warn", "sync", "delta_post_slow", map[string]string{
			"elapsedMs": strconv.FormatInt(elapsed.Milliseconds(), 10),
			"bytes":     strconv.Itoa(buf.Len()),
			"msgs":      strconv.Itoa(deltaRes.Messages.Affected),
			"runs":      strconv.Itoa(deltaRes.RoutineRunsInserted),
		})
	}
	sessIns := deltaRes.SessionsSynced
	msgRes := deltaRes.Messages
	msgIns := msgRes.Affected
	runIns := deltaRes.RoutineRunsInserted
	ackIns := deltaRes.RoutineAcksSynced
	watchIns := deltaRes.RoutineWatchStatesSynced
	predIns := deltaRes.ComposerPredictionsSynced
	if msgIns > 0 || runIns > 0 || sessIns > 0 || ackIns > 0 || watchIns > 0 || deltaRes.CacheWindowProfilesUpdated > 0 || deltaRes.BotReadStatesSynced > 0 || predIns > 0 || deltaRes.CompactionBlocksSynced > 0 {
		s.hub.InvalidateBotStatusCache("")
	}
	if msgIns > 0 {
		if mem := s.hub.Memory(); mem != nil {
			mem.TriggerEmbedBackfill()
		}
	}
	if runIns > 0 || ackIns > 0 || watchIns > 0 {
		totalEvents := len(delta.RoutineRuns) + len(delta.RoutineErrorAcks) + len(delta.RoutineWatchStates)
		if totalEvents == 1 {
			var bid string
			switch {
			case len(delta.RoutineRuns) == 1:
				bid = strings.TrimSpace(delta.RoutineRuns[0].BotID)
			case len(delta.RoutineErrorAcks) == 1:
				bid = strings.TrimSpace(delta.RoutineErrorAcks[0].BotID)
			case len(delta.RoutineWatchStates) == 1:
				bid = strings.TrimSpace(delta.RoutineWatchStates[0].BotID)
			}
			if bid != "" {
				s.hub.BroadcastEvent("routine_updated", bid, map[string]any{"botId": bid, "synced": true})
			}
		} else {
			seenBots := make(map[string]struct{}, min(totalEvents, 16))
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
			for _, ws := range delta.RoutineWatchStates {
				if bid := strings.TrimSpace(ws.BotID); bid != "" {
					seenBots[bid] = struct{}{}
				}
			}
			for bid := range seenBots {
				s.hub.BroadcastEvent("routine_updated", bid, map[string]any{"botId": bid, "synced": true})
			}
		}
	}
	if msgIns > 0 {
		s.broadcastSyncedMessages(msgRes.Inserted, msgRes.Updated, msgRes.TouchedBots, msgIns)
	}
	if deltaRes.BotReadStatesSynced > 0 || msgIns > 0 {
		seenReadBots := make(map[string]struct{}, len(deltaRes.BotReadStatesChangedBots)+len(msgRes.TouchedBots))
		for _, bid := range deltaRes.BotReadStatesChangedBots {
			if bid = strings.TrimSpace(bid); bid != "" {
				seenReadBots[bid] = struct{}{}
			}
		}
		for _, bid := range msgRes.TouchedBots {
			if bid = strings.TrimSpace(bid); bid != "" {
				seenReadBots[bid] = struct{}{}
			}
		}
		for bid := range seenReadBots {
			s.hub.BroadcastBotReadState(bid)
		}
	}
	if predIns > 0 {
		s.hub.NotifySyncedComposerPredictions(deltaRes.AppliedComposerPredictions)
	}
	if deltaRes.PinnedArtifactsSynced > 0 {
		for _, bid := range deltaRes.PinnedArtifactsChangedBots {
			if bid = strings.TrimSpace(bid); bid != "" {
				s.hub.BroadcastPinnedArtifacts(bid)
			}
		}
	}
	if len(deltaRes.AppliedConflictResolutions) > 0 {
		projectRoot := ""
		if cfg := s.hub.Config(); cfg != nil {
			projectRoot = cfg.ProjectRoot
		}
		if syncer.CleanupResolvedConflictCopies(projectRoot, store, deltaRes.AppliedConflictResolutions) > 0 {
			s.syncService().InvalidateManifestCache()
		}
		s.fleetRuntime().InvalidateStatus()
		for _, cf := range deltaRes.AppliedConflictResolutions {
			s.hub.BroadcastEvent("sync_conflict_resolved", "", cf)
		}
		s.hub.SyncSystemAlerts()
	}
	if sessIns > 0 {
		seenSessionBots := make(map[string]struct{}, len(delta.Sessions))
		for _, sr := range delta.Sessions {
			if bid := strings.TrimSpace(sr.BotID); bid != "" {
				seenSessionBots[bid] = struct{}{}
			}
		}
		for bid := range seenSessionBots {
			if sts, sErr := s.hub.Status(bid); sErr == nil && len(sts) == 1 {
				s.hub.BroadcastLocalSSE("bot_status", bid, sts[0])
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "messagesInserted": msgIns, "routineRunsInserted": runIns, "routineAcksSynced": ackIns, "sessionsSynced": sessIns, "turnTelemetrySynced": deltaRes.TurnTelemetrySynced, "cacheWindowProfilesUpdated": deltaRes.CacheWindowProfilesUpdated, "botReadStatesSynced": deltaRes.BotReadStatesSynced, "composerPredictionsSynced": predIns, "pinnedArtifactsSynced": deltaRes.PinnedArtifactsSynced, "compactionBlocksSynced": deltaRes.CompactionBlocksSynced, "conflictResolutionsSynced": deltaRes.ConflictResolutionsSynced})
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
	if tunnel.IsMeshURL(a) || tunnel.IsMeshURL(b) {
		if !tunnel.IsMeshURL(a) || !tunnel.IsMeshURL(b) {
			return false
		}
		linkA, _ := tunnel.ExtractTokenFromLink(a)
		linkB, _ := tunnel.ExtractTokenFromLink(b)
		return linkA != "" && tunnel.CanonicalizeMeshURL(linkA) == tunnel.CanonicalizeMeshURL(linkB)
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
	if lowerPeer := strings.ToLower(peerURL); tunnel.IsMeshURL(peerURL) || strings.HasPrefix(lowerPeer, "tailcat://") || strings.HasPrefix(lowerPeer, "tailscale://") {
		if tunnel.IsMeshURL(peerURL) {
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
	meshSynced := false
	if rawMeshLink != "" && s.hub.MeshSync() != nil {
		cleanLink, _ := tunnel.ExtractTokenFromLink(rawMeshLink)
		cleanLink = strings.TrimRight(strings.TrimSpace(cleanLink), "/")
		if pid, addr, perr := tunnel.ParseMeshLink(cleanLink); perr == nil && pid != nil && !pid.IsZero() {
			if addr != "" && s.hub.MeshNode() != nil {
				s.hub.MeshNode().AddPeerHint(*pid, addr)
			}
			if mres, merr := s.syncPeerViaMesh(r.Context(), "mesh-peer", *pid); merr == nil {
				meshSyncRes = mres
				meshSynced = true
			}
		}
	}
	httpOpts := syncer.SyncOptions{
		SkipMedia:    meshSynced,
		SkipMessages: meshSynced,
	}
	svc := s.syncService()
	var (
		summary syncer.SyncSummary
		err     error
	)
	if pull {
		summary, err = svc.PullFromPeerWithOptions(r.Context(), cli, peerURL, peerToken, httpOpts)
		if err == nil && summary.FilesSynced > 0 {
			_ = s.hub.SyncMemoryFromDisk(r.Context())
		}
	} else {
		summary, err = svc.PushToPeerWithOptions(r.Context(), cli, peerURL, peerToken, httpOpts)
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
	maxAutoSyncBackoff      = 10 * time.Minute
)

func nextAutoSyncDelay(base time.Duration, consecutiveFailures int) time.Duration {
	if base <= 0 {
		base = defaultAutoSyncInterval
	}
	if consecutiveFailures <= 0 {
		return base
	}
	capDelay := maxAutoSyncBackoff
	if base > capDelay {
		return base
	}
	delay := base
	for i := 0; i < consecutiveFailures; i++ {
		if delay >= capDelay/2 {
			return capDelay
		}
		delay *= 2
	}
	return delay
}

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
	// Pre-warm the manifest snapshot + gzip payload off the HTTP request path so
	// the first peer autoSync poll hits a warm in-memory cache.
	s.scheduleManifestPrewarm()
	consecutiveFailures := 0
	for {
		interval := nextAutoSyncDelay(s.autoSyncInterval(), consecutiveFailures)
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
			consecutiveFailures = 0
			continue
		}
		synced, skipped := s.runAutoSyncCycleWithStatus(ctx)
		if skipped {
			continue
		}
		if synced > 0 {
			consecutiveFailures = 0
		} else if consecutiveFailures < 8 {
			consecutiveFailures++
		}
	}
}
func (s *HTTPServer) runAutoSyncCycle(ctx context.Context) int {
	synced, _ := s.runAutoSyncCycleWithStatus(ctx)
	return synced
}
func (s *HTTPServer) runAutoSyncCycleWithStatus(ctx context.Context) (int, bool) {
	if ctx == nil || ctx.Err() != nil {
		return 0, true
	}
	if !s.autoSyncInFlight.CompareAndSwap(false, true) {
		return 0, true
	}
	defer s.autoSyncInFlight.Store(false)
	_, syncedPeers, _, _, _ := s.syncConfiguredPeers(ctx, "both")
	return syncedPeers, false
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
