package syncer

import (
	"bot-hub/internal/config"
	"bot-hub/internal/state"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"
)

type SyncSummary struct {
	Direction         string   `json:"direction"`
	PeerURL           string   `json:"peerUrl,omitempty"`
	PortableBots      int      `json:"portableBots"`
	ConfigChanged     bool     `json:"configChanged"`
	FilesChecked      int      `json:"filesChecked"`
	FilesSynced       int      `json:"filesSynced"`
	MessagesSynced    int      `json:"messagesSynced"`
	SessionsSynced    int      `json:"sessionsSynced,omitempty"`
	RoutineRunsSynced int      `json:"routineRunsSynced"`
	RoutineAcksSynced int      `json:"routineAcksSynced,omitempty"`
	Conflicts         []string `json:"conflicts,omitempty"`
	CompletedAt       string   `json:"completedAt"`
}
type PullOptions struct {
	SkipPortable bool
}
type SyncStatus struct {
	HostID           string       `json:"hostId"`
	Role             string       `json:"role"`
	PeerURL          string       `json:"peerUrl,omitempty"`
	GitEnabled       bool         `json:"gitEnabled"`
	WebDAVEnabled    bool         `json:"webdavEnabled"`
	WebDAVPrefix     string       `json:"webdavPrefix,omitempty"`
	WebDAVReadOnly   bool         `json:"webdavReadOnly"`
	LastSync         *SyncSummary `json:"lastSync,omitempty"`
	LastCheckpoint   string       `json:"lastCheckpoint,omitempty"`
	LastCheckpointOK bool         `json:"lastCheckpointOk,omitempty"`
	LastError        string       `json:"lastError,omitempty"`
}
type ApplyPortableFunc func(bundle config.PortableBundle) (changed bool, added []string, updated []string, cfgSnap *config.HubConfig, err error)
type ExportPortableFunc func(sourceHost string) config.PortableBundle
type manifestFlightCall struct {
	done chan struct{}
	snap *ManifestSnapshot
	err  error
}

type manifestCacheKey struct {
	projectRoot  string
	includeMedia bool
}

type manifestCacheEntry struct {
	snap       *ManifestSnapshot
	expiresAt  time.Time
	staleUntil time.Time
}

type fileHashCacheEntry struct {
	size      int64
	mtimeUnix int64
	sha256    string
}

type peerManifestCacheEntry struct {
	etag     string
	manifest Manifest
}

type peerPortableCacheEntry struct {
	etag   string
	bundle config.PortableBundle
}

// PortableExportSnapshot holds a coalesced portable bundle export and its
// pre-marshaled JSON bytes / weak ETag for concurrent GET /api/sync/portable
// callers.
type PortableExportSnapshot struct {
	Bundle    config.PortableBundle
	ETag      string
	JSONBytes []byte
}

type portableExportFlightCall struct {
	done chan struct{}
	snap PortableExportSnapshot
	err  error
}

const (
	defaultManifestCacheTTL   = 10 * time.Second
	defaultManifestStaleTTL   = 5 * time.Minute
	fileHashCacheMaxEntries   = 16384
	peerManifestCacheMaxPeers = 64
	peerPortableCacheMaxPeers = 64
)

type peerOversizedSkipKey struct {
	peerBase string
	relPath  string
}

type peerOversizedSkipEntry struct {
	sha256    string
	deleted   bool
	expiresAt time.Time
}

const (
	peerOversizedSkipTTL        = 30 * time.Minute
	peerOversizedSkipMaxEntries = 512
)

// ErrPeerFileSkippedOversized indicates the remote peer rejected a file push
// because the peer's local copy or the payload exceeds MaxSyncFileSize.
var ErrPeerFileSkippedOversized = errors.New("peer skipped oversized file")

type Syncer struct {
	cfg    *config.HubConfig
	store  *state.Store
	hostID string
	opMu,
	mu sync.Mutex
	peerPushMu,
	peerPullMu        map[string]*sync.Mutex
	peerGzipOK        map[string]bool
	peerOversizedSkip map[peerOversizedSkipKey]peerOversizedSkipEntry
	peerManifestCache map[string]peerManifestCacheEntry
	peerPortableCache map[string]peerPortableCacheEntry
	manifestMu        sync.RWMutex
	manifestFlight    map[manifestCacheKey]*manifestFlightCall
	manifestCache     map[manifestCacheKey]manifestCacheEntry
	manifestCacheGen  uint64
	manifestCacheTTL  time.Duration
	manifestStaleTTL  time.Duration
	fileHashCache     map[string]fileHashCacheEntry
	portableFlightMu  sync.Mutex
	portableFlight    *portableExportFlightCall
	fileSyncMu        sync.Mutex
	glueSyncedOnce    bool
	applyPortableFn   ApplyPortableFunc
	exportPortableFn  ExportPortableFunc
	syncConfigFn      func() *config.SyncConfig
	lastSync          *SyncSummary
	lastCheckpoint    string
	lastCheckpointOK  bool
	lastError         string
}

func New(cfg *config.HubConfig) *Syncer {
	return NewWithStore(cfg, nil)
}
func NewWithStore(cfg *config.HubConfig, store *state.Store) *Syncer {
	host, _ := os.Hostname()
	if host = strings.TrimSpace(host); host == "" {
		host = "pebble"
	}
	if store != nil {
		host = store.GetOrCreateHostID(host)
	}
	return &Syncer{cfg: cfg, store: store, hostID: host}
}
func (s *Syncer) SetStore(store *state.Store) {
	s.mu.Lock()
	if s.store = store; store != nil {
		s.hostID = store.GetOrCreateHostID(s.hostID)
	}
	s.mu.Unlock()
}
func (s *Syncer) SetApplyPortableFunc(fn ApplyPortableFunc) {
	s.mu.Lock()
	s.applyPortableFn = fn
	s.mu.Unlock()
}
func (s *Syncer) SetExportPortableFunc(fn ExportPortableFunc) {
	s.mu.Lock()
	s.exportPortableFn = fn
	s.mu.Unlock()
}
func (s *Syncer) SetSyncConfigFunc(fn func() *config.SyncConfig) {
	s.mu.Lock()
	s.syncConfigFn = fn
	s.mu.Unlock()
}
func (s *Syncer) syncConfig() *config.SyncConfig {
	s.mu.Lock()
	fn := s.syncConfigFn
	cfg := s.cfg
	s.mu.Unlock()
	if fn != nil {
		return fn()
	}
	if cfg != nil {
		return cfg.Sync
	}
	return nil
}
func (s *Syncer) applyPortable(bundle config.PortableBundle) (bool, []string, []string, *config.HubConfig, error) {
	s.mu.Lock()
	fn := s.applyPortableFn
	s.mu.Unlock()
	if fn != nil {
		return fn(bundle)
	}
	changed, added, updated, err := config.ApplyPortable(s.cfg, bundle)
	return changed, added, updated, s.cfg, err
}
func (s *Syncer) exportPortable(sourceHost string) config.PortableBundle {
	s.mu.Lock()
	fn := s.exportPortableFn
	s.mu.Unlock()
	if fn != nil {
		return fn(sourceHost)
	}
	return config.ExportPortable(s.cfg, sourceHost)
}
func (s *Syncer) CheckpointPush(ctx context.Context) (CheckpointResult, error) {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	s.mu.Lock()
	exportFn := s.exportPortableFn
	hostID := s.hostID
	s.mu.Unlock()
	return CheckpointPushWithExport(ctx, s.cfg, hostID, exportFn)
}
func (s *Syncer) CheckpointPull(ctx context.Context) (PullResult, error) {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	s.mu.Lock()
	applyFn := s.applyPortableFn
	s.mu.Unlock()
	return CheckpointPullWithApply(ctx, s.cfg, applyFn)
}
func (s *Syncer) hostAndStore() (string, *state.Store) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hostID, s.store
}
func (s *Syncer) HostID() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hostID
}

// InvalidateManifestCache drops any short-lived cached manifest snapshots so
// subsequent /api/sync/manifest calls immediately reflect local sync writes.
// In-memory fileHashCache entries are validated by (size, mtimeUnix) on every
// lookup, so retaining them avoids redundant SQLite reads and SHA256 re-hashing
// of unchanged files.
func (s *Syncer) InvalidateManifestCache() {
	if s == nil {
		return
	}
	s.manifestMu.Lock()
	s.manifestCache = nil
	s.manifestCacheGen++
	s.manifestMu.Unlock()
}

func (s *Syncer) manifestTTLsLocked() (freshTTL, staleTTL time.Duration) {
	if s.manifestCacheTTL > 0 {
		return s.manifestCacheTTL, s.manifestStaleTTL
	}
	return defaultManifestCacheTTL, defaultManifestStaleTTL
}

func (s *Syncer) seedFileHashCacheLocked(m *Manifest) {
	if m == nil || len(m.Files) == 0 {
		return
	}
	if s.fileHashCache == nil || len(s.fileHashCache)+len(m.Files) > fileHashCacheMaxEntries {
		capHint := len(m.Files)
		if capHint > fileHashCacheMaxEntries {
			capHint = fileHashCacheMaxEntries
		}
		s.fileHashCache = make(map[string]fileHashCacheEntry, capHint)
	}
	for i := range m.Files {
		f := &m.Files[i]
		if f.Deleted || f.SHA256 == "" {
			continue
		}
		if len(s.fileHashCache) >= fileHashCacheMaxEntries {
			break
		}
		s.fileHashCache[f.Path] = fileHashCacheEntry{
			size:      f.Size,
			mtimeUnix: f.ModTimeUnix,
			sha256:    f.SHA256,
		}
	}
}

func (s *Syncer) lookupFileHash(rel string, size, mtimeUnix int64) (string, bool) {
	s.manifestMu.RLock()
	ent, ok := s.fileHashCache[rel]
	s.manifestMu.RUnlock()
	if ok && ent.size == size && ent.mtimeUnix == mtimeUnix && ent.sha256 != "" {
		return ent.sha256, true
	}
	return "", false
}

func (s *Syncer) storeFileHash(rel string, size, mtimeUnix int64, sha string) {
	if rel == "" || sha == "" {
		return
	}
	s.manifestMu.Lock()
	if s.fileHashCache == nil || len(s.fileHashCache) >= fileHashCacheMaxEntries {
		s.fileHashCache = make(map[string]fileHashCacheEntry, 256)
	}
	s.fileHashCache[rel] = fileHashCacheEntry{
		size:      size,
		mtimeUnix: mtimeUnix,
		sha256:    sha,
	}
	s.manifestMu.Unlock()
}

// OpenSyncedFile opens a syncable file for streaming, checking Syncer's
// in-memory (size, mtime) -> SHA256 cache before querying SQLite or hashing
// the file on disk.
func (s *Syncer) OpenSyncedFile(projectRoot, relPath string, store *state.Store) (io.ReadCloser, FileEntry, error) {
	if s == nil {
		return OpenSyncedFileWithStore(projectRoot, relPath, store)
	}
	return openSyncedFileWithLookup(projectRoot, relPath, store, s.lookupFileHash, s.storeFileHash)
}

// ExportPortableCoalesced deduplicates concurrent GET /api/sync/portable
// exports and JSON marshaling across simultaneous peer polls without caching
// across sequential requests (preserving immediate freshness after mutations).
func (s *Syncer) ExportPortableCoalesced(exportFn func(hostID string) config.PortableBundle) (PortableExportSnapshot, error) {
	if s == nil || exportFn == nil {
		return PortableExportSnapshot{}, errors.New("portable export unavailable")
	}
	s.portableFlightMu.Lock()
	if inFlight := s.portableFlight; inFlight != nil {
		s.portableFlightMu.Unlock()
		<-inFlight.done
		return inFlight.snap, inFlight.err
	}
	call := &portableExportFlightCall{done: make(chan struct{})}
	s.portableFlight = call
	s.portableFlightMu.Unlock()

	hostID := s.HostID()
	bundle := exportFn(hostID)
	raw, err := json.Marshal(bundle)
	var etag string
	if ch := strings.TrimSpace(bundle.ContentHash); ch != "" {
		etag = `W/"` + ch + `"`
	}
	call.snap = PortableExportSnapshot{
		Bundle:    bundle,
		ETag:      etag,
		JSONBytes: raw,
	}
	call.err = err

	s.portableFlightMu.Lock()
	if s.portableFlight == call {
		s.portableFlight = nil
	}
	s.portableFlightMu.Unlock()
	close(call.done)
	return call.snap, call.err
}

func (s *Syncer) triggerManifestRefreshAsync(key manifestCacheKey, projectRoot string, store *state.Store, includeMedia bool) {
	hostID := s.HostID()
	s.manifestMu.Lock()
	if s.manifestFlight == nil {
		s.manifestFlight = make(map[manifestCacheKey]*manifestFlightCall)
	}
	if _, ok := s.manifestFlight[key]; ok {
		s.manifestMu.Unlock()
		return
	}
	startGen := s.manifestCacheGen
	freshTTL, staleTTL := s.manifestTTLsLocked()
	call := &manifestFlightCall{done: make(chan struct{})}
	s.manifestFlight[key] = call
	s.manifestMu.Unlock()

	go func() {
		m, err := BuildManifestWithStore(projectRoot, hostID, store, includeMedia)
		var snap *ManifestSnapshot
		if err == nil && m != nil {
			snap = NewManifestSnapshot(m)
		}
		call.snap, call.err = snap, err

		s.manifestMu.Lock()
		delete(s.manifestFlight, key)
		if err == nil && snap != nil && s.manifestCacheGen == startGen {
			if s.manifestCache == nil {
				s.manifestCache = make(map[manifestCacheKey]manifestCacheEntry)
			}
			now := time.Now()
			var staleUntil time.Time
			if staleTTL > 0 {
				staleUntil = now.Add(freshTTL + staleTTL)
			}
			s.manifestCache[key] = manifestCacheEntry{
				snap:       snap,
				expiresAt:  now.Add(freshTTL),
				staleUntil: staleUntil,
			}
			s.seedFileHashCacheLocked(snap.Manifest)
		}
		s.manifestMu.Unlock()
		close(call.done)
	}()
}

// BuildManifestSnapshotCoalesced deduplicates concurrent in-flight manifest
// builds, caches precomputed ETags and serialized JSON/gzip bytes, and serves
// stale-while-revalidate snapshots during steady-state polling so /api/sync/manifest
// (both 200 and 304) completes in microseconds without blocking on disk walks.
// Any local sync write calls InvalidateManifestCache(), forcing an immediate
// synchronous rebuild on the next request.
func (s *Syncer) BuildManifestSnapshotCoalesced(projectRoot string, store *state.Store, includeMedia bool) (*ManifestSnapshot, error) {
	key := manifestCacheKey{projectRoot: projectRoot, includeMedia: includeMedia}
	now := time.Now()

	// Lock-free-for-readers fast path under RLock.
	s.manifestMu.RLock()
	if cached, ok := s.manifestCache[key]; ok && cached.snap != nil {
		if now.Before(cached.expiresAt) {
			s.manifestMu.RUnlock()
			return cached.snap, nil
		}
		if !cached.staleUntil.IsZero() && now.Before(cached.staleUntil) {
			s.manifestMu.RUnlock()
			s.triggerManifestRefreshAsync(key, projectRoot, store, includeMedia)
			return cached.snap, nil
		}
	}
	s.manifestMu.RUnlock()

	hostID := s.HostID()
	s.manifestMu.Lock()
	freshTTL, staleTTL := s.manifestTTLsLocked()
	if cached, ok := s.manifestCache[key]; ok && cached.snap != nil {
		if now.Before(cached.expiresAt) {
			s.manifestMu.Unlock()
			return cached.snap, nil
		}
		if !cached.staleUntil.IsZero() && now.Before(cached.staleUntil) {
			s.manifestMu.Unlock()
			s.triggerManifestRefreshAsync(key, projectRoot, store, includeMedia)
			return cached.snap, nil
		}
	}
	if !includeMedia {
		mediaKey := manifestCacheKey{projectRoot: projectRoot, includeMedia: true}
		if mediaCached, ok := s.manifestCache[mediaKey]; ok && mediaCached.snap != nil {
			fresh := now.Before(mediaCached.expiresAt)
			staleOK := !fresh && !mediaCached.staleUntil.IsZero() && now.Before(mediaCached.staleUntil)
			if fresh || staleOK {
				derived := NewManifestSnapshot(filterManifestExcludeMedia(mediaCached.snap.Manifest))
				if s.manifestCache == nil {
					s.manifestCache = make(map[manifestCacheKey]manifestCacheEntry)
				}
				s.manifestCache[key] = manifestCacheEntry{
					snap:       derived,
					expiresAt:  mediaCached.expiresAt,
					staleUntil: mediaCached.staleUntil,
				}
				s.manifestMu.Unlock()
				if staleOK {
					s.triggerManifestRefreshAsync(mediaKey, projectRoot, store, true)
				}
				return derived, nil
			}
		}
	}
	if s.manifestFlight == nil {
		s.manifestFlight = make(map[manifestCacheKey]*manifestFlightCall)
	}
	if inFlight, ok := s.manifestFlight[key]; ok {
		s.manifestMu.Unlock()
		<-inFlight.done
		return inFlight.snap, inFlight.err
	}
	startGen := s.manifestCacheGen
	call := &manifestFlightCall{done: make(chan struct{})}
	s.manifestFlight[key] = call
	s.manifestMu.Unlock()

	m, err := BuildManifestWithStore(projectRoot, hostID, store, includeMedia)
	var snap *ManifestSnapshot
	if err == nil && m != nil {
		snap = NewManifestSnapshot(m)
	}
	call.snap, call.err = snap, err

	s.manifestMu.Lock()
	delete(s.manifestFlight, key)
	if err == nil && snap != nil && s.manifestCacheGen == startGen {
		if s.manifestCache == nil {
			s.manifestCache = make(map[manifestCacheKey]manifestCacheEntry)
		}
		doneAt := time.Now()
		var staleUntil time.Time
		if staleTTL > 0 {
			staleUntil = doneAt.Add(freshTTL + staleTTL)
		}
		s.manifestCache[key] = manifestCacheEntry{
			snap:       snap,
			expiresAt:  doneAt.Add(freshTTL),
			staleUntil: staleUntil,
		}
		s.seedFileHashCacheLocked(snap.Manifest)
	}
	s.manifestMu.Unlock()
	close(call.done)
	return call.snap, call.err
}

// buildManifestFreshCoalesced runs a fresh BuildManifestWithStore (coalescing
// concurrent in-flight builds) and refreshes the warm manifestCache and
// fileHashCache so PushToPeer/PullFromPeer immediately see direct disk writes
// while keeping /api/sync/manifest and /api/sync/file hot.
func (s *Syncer) buildManifestFreshCoalesced(projectRoot string, store *state.Store, includeMedia bool) (*Manifest, error) {
	key := manifestCacheKey{projectRoot: projectRoot, includeMedia: includeMedia}
	hostID := s.HostID()
	s.manifestMu.Lock()
	freshTTL, staleTTL := s.manifestTTLsLocked()
	if s.manifestFlight == nil {
		s.manifestFlight = make(map[manifestCacheKey]*manifestFlightCall)
	}
	if inFlight, ok := s.manifestFlight[key]; ok {
		s.manifestMu.Unlock()
		<-inFlight.done
		if inFlight.err != nil || inFlight.snap == nil {
			return nil, inFlight.err
		}
		return inFlight.snap.Manifest, nil
	}
	startGen := s.manifestCacheGen
	call := &manifestFlightCall{done: make(chan struct{})}
	s.manifestFlight[key] = call
	s.manifestMu.Unlock()

	m, err := BuildManifestWithStore(projectRoot, hostID, store, includeMedia)
	var snap *ManifestSnapshot
	if err == nil && m != nil {
		snap = NewManifestSnapshot(m)
	}
	call.snap, call.err = snap, err

	s.manifestMu.Lock()
	delete(s.manifestFlight, key)
	if err == nil && snap != nil && s.manifestCacheGen == startGen {
		if s.manifestCache == nil {
			s.manifestCache = make(map[manifestCacheKey]manifestCacheEntry)
		}
		doneAt := time.Now()
		var staleUntil time.Time
		if staleTTL > 0 {
			staleUntil = doneAt.Add(freshTTL + staleTTL)
		}
		s.manifestCache[key] = manifestCacheEntry{
			snap:       snap,
			expiresAt:  doneAt.Add(freshTTL),
			staleUntil: staleUntil,
		}
		s.seedFileHashCacheLocked(snap.Manifest)
	}
	s.manifestMu.Unlock()
	close(call.done)
	if err != nil || snap == nil {
		return nil, err
	}
	return snap.Manifest, nil
}

// BuildManifestCoalesced deduplicates concurrent in-flight manifest builds and
// serves cached manifest snapshots (invalidated immediately on local sync writes).
func (s *Syncer) BuildManifestCoalesced(projectRoot string, store *state.Store, includeMedia bool) (*Manifest, error) {
	snap, err := s.BuildManifestSnapshotCoalesced(projectRoot, store, includeMedia)
	if err != nil || snap == nil {
		return nil, err
	}
	return snap.Manifest, nil
}

func filterManifestExcludeMedia(src *Manifest) *Manifest {
	if src == nil {
		return nil
	}
	mediaPrefix := config.DefaultMediaRelDir + "/"
	filtered := make([]FileEntry, 0, len(src.Files))
	for _, f := range src.Files {
		if !strings.HasPrefix(f.Path, mediaPrefix) {
			filtered = append(filtered, f)
		}
	}
	return &Manifest{
		HostID:      src.HostID,
		GeneratedAt: src.GeneratedAt,
		Files:       filtered,
	}
}

func (s *Syncer) fetchPeerManifest(ctx context.Context, cli *http.Client, base, token string) (Manifest, error) {
	targetURL := base + "/api/sync/manifest?media=1"
	s.mu.Lock()
	cached, hasCached := s.peerManifestCache[base]
	s.mu.Unlock()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return Manifest{}, err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if hasCached && cached.etag != "" {
		req.Header.Set("If-None-Match", cached.etag)
	}
	resp, err := cli.Do(req)
	if err != nil {
		return Manifest{}, err
	}
	defer resp.Body.Close()
	s.recordPeerGzip(base, resp)

	if resp.StatusCode == http.StatusNotModified && hasCached {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		if etag := strings.TrimSpace(resp.Header.Get("ETag")); etag != "" && etag != cached.etag {
			s.mu.Lock()
			if s.peerManifestCache == nil {
				s.peerManifestCache = make(map[string]peerManifestCacheEntry)
			}
			cached.etag = etag
			s.peerManifestCache[base] = cached
			s.mu.Unlock()
		}
		return cached.manifest, nil
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return Manifest{}, fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxJSONResponseBytes+1))
	if err != nil {
		return Manifest{}, err
	}
	if len(raw) > maxJSONResponseBytes {
		return Manifest{}, fmt.Errorf("%w (%d bytes)", errJSONResponseTooLarge, maxJSONResponseBytes)
	}
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return Manifest{}, err
	}
	if etag := strings.TrimSpace(resp.Header.Get("ETag")); etag != "" {
		s.mu.Lock()
		if s.peerManifestCache == nil || len(s.peerManifestCache) >= peerManifestCacheMaxPeers {
			s.peerManifestCache = make(map[string]peerManifestCacheEntry)
		}
		s.peerManifestCache[base] = peerManifestCacheEntry{etag: etag, manifest: m}
		s.mu.Unlock()
	}
	return m, nil
}

func (s *Syncer) fetchPeerPortable(ctx context.Context, cli *http.Client, base, token string) (config.PortableBundle, bool, error) {
	targetURL := base + "/api/sync/portable"
	s.mu.Lock()
	cached, hasCached := s.peerPortableCache[base]
	s.mu.Unlock()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return config.PortableBundle{}, false, err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if hasCached && cached.etag != "" {
		req.Header.Set("If-None-Match", cached.etag)
	}
	resp, err := cli.Do(req)
	if err != nil {
		return config.PortableBundle{}, false, err
	}
	defer resp.Body.Close()
	s.recordPeerGzip(base, resp)

	if resp.StatusCode == http.StatusNotModified && hasCached {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		if etag := strings.TrimSpace(resp.Header.Get("ETag")); etag != "" && etag != cached.etag {
			s.mu.Lock()
			if s.peerPortableCache == nil {
				s.peerPortableCache = make(map[string]peerPortableCacheEntry)
			}
			cached.etag = etag
			s.peerPortableCache[base] = cached
			s.mu.Unlock()
		}
		return cached.bundle, true, nil
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxJSONResponseBytes+1))
	if err != nil {
		return config.PortableBundle{}, false, err
	}
	if len(raw) > maxJSONResponseBytes {
		return config.PortableBundle{}, false, fmt.Errorf("%w (%d bytes)", errJSONResponseTooLarge, maxJSONResponseBytes)
	}
	if resp.StatusCode >= 400 {
		return config.PortableBundle{}, false, fmt.Errorf("http %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var bundle config.PortableBundle
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &bundle); err != nil {
			return config.PortableBundle{}, false, err
		}
	}
	if etag := strings.TrimSpace(resp.Header.Get("ETag")); etag != "" {
		s.mu.Lock()
		if s.peerPortableCache == nil || len(s.peerPortableCache) >= peerPortableCacheMaxPeers {
			s.peerPortableCache = make(map[string]peerPortableCacheEntry)
		}
		s.peerPortableCache[base] = peerPortableCacheEntry{etag: etag, bundle: bundle}
		s.mu.Unlock()
	}
	return bundle, false, nil
}
func (s *Syncer) Status() SyncStatus {
	sc := s.syncConfig()
	s.mu.Lock()
	defer s.mu.Unlock()
	st := SyncStatus{HostID: s.hostID, Role: sc.EffectiveRole(), GitEnabled: sc.GitEnabled(), WebDAVEnabled: sc.WebDAVEnabled(), WebDAVReadOnly: sc.WebDAVReadOnly(), LastSync: s.lastSync, LastCheckpoint: s.lastCheckpoint, LastCheckpointOK: s.lastCheckpointOK, LastError: s.lastError}
	if sc != nil {
		if st.PeerURL = sanitizePublicPeerURL(sc.PeerURL); sc.WebDAV != nil && sc.WebDAV.Enabled {
			st.WebDAVPrefix = sc.WebDAV.EffectivePrefix()
		}
	}
	return st
}
func (s *Syncer) RecordCheckpoint(ok bool, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastCheckpoint = time.Now().UTC().Format(time.RFC3339)
	if s.lastCheckpointOK = ok; err != nil {
		s.lastError = err.Error()
	} else {
		s.lastError = ""
	}
}
func (s *Syncer) PullFromPeer(ctx context.Context, client *http.Client, peerBaseURL, peerToken string) (SyncSummary, error) {
	return s.PullFromPeerWithOptions(ctx, client, peerBaseURL, peerToken, PullOptions{})
}
func (s *Syncer) PullFromPeerWithOptions(ctx context.Context, client *http.Client, peerBaseURL, peerToken string, opts PullOptions) (SyncSummary, error) {
	if s.cfg == nil {
		return SyncSummary{}, errors.New("syncer config is nil")
	}
	base, tok, cli := s.resolvePeer(client, peerBaseURL, peerToken)
	if base == "" {
		return SyncSummary{}, errors.New("peerUrl is required")
	}
	peerKey := sanitizeHostTag(base)
	pullLock := s.peerPullLock(peerKey)
	pullLock.Lock()
	defer pullLock.Unlock()
	var (
		bundle         config.PortableBundle
		changed        bool
		cfgSnap        *config.HubConfig
		remoteManifest Manifest
		portableErr    error
		manifestErr    error
	)
	var fetchWG sync.WaitGroup
	if !opts.SkipPortable {
		fetchWG.Add(1)
		go func() {
			defer fetchWG.Done()
			bundle, _, portableErr = s.fetchPeerPortable(ctx, cli, base, tok)
		}()
	}
	fetchWG.Add(1)
	go func() {
		defer fetchWG.Done()
		remoteManifest, manifestErr = s.fetchPeerManifest(ctx, cli, base, tok)
	}()
	fetchWG.Wait()
	if portableErr != nil {
		s.recordErr(portableErr)
		return SyncSummary{}, fmt.Errorf("fetch peer portable config: %w", portableErr)
	}
	if !opts.SkipPortable {
		var err error
		if changed, _, _, cfgSnap, err = s.applyPortable(bundle); err != nil {
			s.recordErr(err)
			return SyncSummary{}, fmt.Errorf("apply portable config: %w", err)
		}
	}
	if cfgSnap == nil {
		cfgSnap = s.cfg
	}
	s.mu.Lock()
	needGlue := changed || !s.glueSyncedOnce
	s.mu.Unlock()
	if needGlue {
		if err := RebuildWorkspaceGlue(cfgSnap); err != nil {
			s.recordErr(err)
			return SyncSummary{}, err
		}
		s.mu.Lock()
		s.glueSyncedOnce = true
		s.mu.Unlock()
	}
	if manifestErr != nil {
		s.recordErr(manifestErr)
		return SyncSummary{}, fmt.Errorf("fetch peer manifest: %w", manifestErr)
	}
	hostID, store := s.hostAndStore()
	var (
		synced     int
		conflicts  []string
		fileErr    error
		msgSynced  int
		runSynced  int
		ackSynced  int
		sessSynced int
		deltaErr   error
	)
	var phaseWG sync.WaitGroup
	phaseWG.Add(2)
	go func() {
		defer phaseWG.Done()
		localManifest, err := s.buildManifestFreshCoalesced(s.cfg.ProjectRoot, store, true)
		if err != nil {
			fileErr = err
			return
		}
		localMap := make(map[string]FileEntry, len(localManifest.Files))
		for _, f := range localManifest.Files {
			localMap[f.Path] = f
		}
		toApply := make([]FileEntry, 0)
		for _, rf := range remoteManifest.Files {
			if rf.UpdatedBy == "" {
				rf.UpdatedBy = remoteManifest.HostID
			}
			if lf, ok := localMap[rf.Path]; ok {
				if len(rf.VC) > 0 && len(lf.VC) > 0 {
					if ord := lf.VC.Compare(rf.VC); ord == VCEqual || ord == VCAfter {
						continue
					}
				} else if !rf.Deleted && !lf.Deleted && lf.SHA256 == rf.SHA256 {
					continue
				}
			} else if rf.Deleted && store == nil {
				continue
			}
			if err := CheckLocalFileOversized(s.cfg.ProjectRoot, rf.Path); errors.Is(err, ErrLocalFileExceedsMaxSyncSize) {
				continue
			}
			toApply = append(toApply, rf)
		}
		if len(toApply) == 0 {
			return
		}
		type fetchedFile struct {
			entry FileEntry
			data  []byte
			err   error
		}
		fetched := make([]fetchedFile, len(toApply))
		var downloadJobs []int
		for i, rf := range toApply {
			if fetched[i].entry = rf; !rf.Deleted {
				downloadJobs = append(downloadJobs, i)
			}
		}
		if len(downloadJobs) > 0 {
			workers := 8
			if len(downloadJobs) < workers {
				workers = len(downloadJobs)
			}
			jobCh := make(chan int, len(downloadJobs))
			for _, idx := range downloadJobs {
				jobCh <- idx
			}
			close(jobCh)
			var dlWG sync.WaitGroup
			for w := 0; w < workers; w++ {
				dlWG.Add(1)
				go func() {
					defer dlWG.Done()
					for idx := range jobCh {
						if ctx.Err() != nil {
							fetched[idx].err = ctx.Err()
							continue
						}
						data, fErr := fetchPeerFile(ctx, cli, base, tok, fetched[idx].entry.Path)
						fetched[idx].data = data
						fetched[idx].err = fErr
					}
				}()
			}
			dlWG.Wait()
		}
		batchItems := make([]RemoteFileApplyItem, 0, len(fetched))
		for _, item := range fetched {
			if item.err != nil {
				fileErr = fmt.Errorf("apply %s: %w", item.entry.Path, item.err)
				return
			}
			batchItems = append(batchItems, RemoteFileApplyItem{
				Entry: item.entry,
				Data:  item.data,
			})
		}
		s.fileSyncMu.Lock()
		synced, conflicts, fileErr = ApplyRemoteFileEntriesBatch(s.cfg.ProjectRoot, hostID, store, batchItems)
		s.fileSyncMu.Unlock()
		if fileErr != nil {
			return
		}
		if synced > 0 {
			s.InvalidateManifestCache()
		}
	}()
	go func() {
		defer phaseWG.Done()
		msgSynced, runSynced, ackSynced, sessSynced, deltaErr = s.pullDelta(ctx, cli, base, tok, remoteManifest.HostID)
	}()
	phaseWG.Wait()
	if fileErr != nil {
		s.recordErr(fileErr)
		return SyncSummary{}, fileErr
	}
	if deltaErr != nil {
		s.recordErr(deltaErr)
		return SyncSummary{}, fmt.Errorf("pull delta: %w", deltaErr)
	}
	summary := SyncSummary{Direction: "pull", PeerURL: sanitizePublicPeerURL(base), PortableBots: len(bundle.Bots), ConfigChanged: changed, FilesChecked: len(remoteManifest.Files), FilesSynced: synced, MessagesSynced: msgSynced, SessionsSynced: sessSynced, RoutineRunsSynced: runSynced, RoutineAcksSynced: ackSynced, Conflicts: conflicts, CompletedAt: time.Now().UTC().Format(time.RFC3339)}
	s.recordSync(summary)
	return summary, nil
}
func (s *Syncer) peerPullLock(peerKey string) *sync.Mutex {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.peerPullMu == nil {
		s.peerPullMu = make(map[string]*sync.Mutex)
	}
	m := s.peerPullMu[peerKey]
	if m == nil {
		m = &sync.Mutex{}
		s.peerPullMu[peerKey] = m
	}
	return m
}
func (s *Syncer) peerPushLock(peerKey string) *sync.Mutex {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.peerPushMu == nil {
		s.peerPushMu = make(map[string]*sync.Mutex)
	}
	m := s.peerPushMu[peerKey]
	if m == nil {
		m = &sync.Mutex{}
		s.peerPushMu[peerKey] = m
	}
	return m
}
func (s *Syncer) PushPortableToPeer(ctx context.Context, client *http.Client, peerBaseURL, peerToken string) (bool, error) {
	if s == nil || s.cfg == nil {
		return false, errors.New("syncer config is nil")
	}
	base, tok, cli := s.resolvePeer(client, peerBaseURL, peerToken)
	if base == "" {
		return false, errors.New("peerUrl is required")
	}
	hostID, _ := s.hostAndStore()
	bundle := s.exportPortable(hostID)
	var applyResp struct {
		Changed bool `json:"changed"`
	}
	if err := s.doPeerJSON(ctx, cli, base, http.MethodPost, base+"/api/sync/portable", tok, bundle, &applyResp); err != nil {
		return false, fmt.Errorf("push portable config: %w", err)
	}
	return applyResp.Changed, nil
}

// PushPortableBytesToPeer pushes a pre-serialized PortableBundle JSON payload
// to a peer, allowing N-peer fanout to export and marshal once.
func (s *Syncer) PushPortableBytesToPeer(ctx context.Context, client *http.Client, peerBaseURL, peerToken string, rawBundle []byte) (bool, error) {
	if s == nil || s.cfg == nil {
		return false, errors.New("syncer config is nil")
	}
	base, tok, cli := s.resolvePeer(client, peerBaseURL, peerToken)
	if base == "" {
		return false, errors.New("peerUrl is required")
	}
	var applyResp struct {
		Changed bool `json:"changed"`
	}
	if err := s.doPeerJSON(ctx, cli, base, http.MethodPost, base+"/api/sync/portable", tok, json.RawMessage(rawBundle), &applyResp); err != nil {
		return false, fmt.Errorf("push portable config: %w", err)
	}
	return applyResp.Changed, nil
}
func (s *Syncer) PushDeltaToPeer(ctx context.Context, client *http.Client, peerBaseURL, peerToken, peerHost string, extraMsgUIDs []string) (int, error) {
	if s == nil || s.cfg == nil {
		return 0, errors.New("syncer config is nil")
	}
	base, tok, cli := s.resolvePeer(client, peerBaseURL, peerToken)
	if base == "" {
		return 0, errors.New("peerUrl is required")
	}
	peerKey := sanitizeHostTag(peerHost)
	if peerKey == "" {
		peerKey = sanitizeHostTag(base)
	}
	plock := s.peerPushLock(peerKey)
	plock.Lock()
	defer plock.Unlock()
	msgSynced, _, _, err := s.pushDelta(ctx, cli, base, tok, peerHost)
	if err != nil {
		return msgSynced, err
	}
	if len(extraMsgUIDs) > 0 {
		if _, store := s.hostAndStore(); store != nil {
			if extraRows, eErr := store.ExportMessagesByUIDs(extraMsgUIDs, peerHost); eErr == nil && len(extraRows) > 0 {
				sessions := mergeReferencedSessions(store, nil, extraRows)
				delta := state.SyncDelta{Messages: extraRows, Sessions: sessions}
				var resp struct {
					MessagesInserted int `json:"messagesInserted"`
				}
				if pErr := s.doPeerJSON(ctx, cli, base, http.MethodPost, base+"/api/sync/delta", tok, delta, &resp); pErr != nil {
					return msgSynced, pErr
				}
				msgSynced += resp.MessagesInserted
			}
		}
	}
	return msgSynced, nil
}
func (s *Syncer) PushToPeer(ctx context.Context, client *http.Client, peerBaseURL, peerToken string) (SyncSummary, error) {
	if s.cfg == nil {
		return SyncSummary{}, errors.New("syncer config is nil")
	}
	base, tok, cli := s.resolvePeer(client, peerBaseURL, peerToken)
	if base == "" {
		return SyncSummary{}, errors.New("peerUrl is required")
	}
	hostID, store := s.hostAndStore()
	bundle := s.exportPortable(hostID)
	var (
		applyResp struct {
			Changed bool `json:"changed"`
		}
		portableErr    error
		remoteManifest Manifest
		manifestErr    error
		localManifest  *Manifest
		localErr       error
	)
	var prepWG sync.WaitGroup
	prepWG.Add(3)
	go func() {
		defer prepWG.Done()
		portableErr = s.doPeerJSON(ctx, cli, base, http.MethodPost, base+"/api/sync/portable", tok, bundle, &applyResp)
	}()
	go func() {
		defer prepWG.Done()
		remoteManifest, manifestErr = s.fetchPeerManifest(ctx, cli, base, tok)
	}()
	go func() {
		defer prepWG.Done()
		localManifest, localErr = s.buildManifestFreshCoalesced(s.cfg.ProjectRoot, store, true)
	}()
	prepWG.Wait()
	if portableErr != nil {
		s.recordErr(portableErr)
		return SyncSummary{}, fmt.Errorf("push portable config: %w", portableErr)
	}
	if localErr != nil {
		s.recordErr(localErr)
		return SyncSummary{}, localErr
	}
	if manifestErr != nil {
		s.recordErr(manifestErr)
		return SyncSummary{}, fmt.Errorf("fetch peer manifest: %w", manifestErr)
	}
	remoteMap := make(map[string]FileEntry, len(remoteManifest.Files))
	for _, f := range remoteManifest.Files {
		remoteMap[f.Path] = f
	}
	now := time.Now()
	toPush := make([]FileEntry, 0)
	for _, lf := range localManifest.Files {
		if rf, ok := remoteMap[lf.Path]; ok {
			if len(lf.VC) > 0 && len(rf.VC) > 0 {
				if ord := rf.VC.Compare(lf.VC); ord == VCEqual || ord == VCAfter {
					continue
				}
			} else if !lf.Deleted && !rf.Deleted && rf.SHA256 == lf.SHA256 {
				continue
			}
		} else if lf.Deleted && store == nil {
			continue
		}
		if s.isPeerFileOversizedSkipped(base, lf.Path, lf.SHA256, lf.Deleted, now) {
			continue
		}
		toPush = append(toPush, lf)
	}
	var (
		synced     int
		conflicts  []string
		fileErr    error
		msgSynced  int
		runSynced  int
		sessSynced int
		deltaErr   error
	)
	var phaseWG sync.WaitGroup
	phaseWG.Add(2)
	go func() {
		defer phaseWG.Done()
		if len(toPush) == 0 {
			return
		}
		type pushResult struct {
			pushed   bool
			conflict string
			err      error
		}
		results := make([]pushResult, len(toPush))
		workers := 8
		if len(toPush) < workers {
			workers = len(toPush)
		}
		jobCh := make(chan int, len(toPush))
		for i := range toPush {
			jobCh <- i
		}
		close(jobCh)
		var pushWG sync.WaitGroup
		for w := 0; w < workers; w++ {
			pushWG.Add(1)
			go func() {
				defer pushWG.Done()
				for i := range jobCh {
					if ctx.Err() != nil {
						results[i].err = ctx.Err()
						continue
					}
					lf := toPush[i]
					var data []byte
					if !lf.Deleted {
						var rErr error
						if data, lf, rErr = readSyncedFileForPush(s.cfg.ProjectRoot, lf); rErr != nil {
							continue
						}
					}
					conflict, err := pushPeerFileWithGzip(ctx, cli, base, tok, hostID, lf, data, s.peerSupportsGzip(base))
					if err != nil {
						if errors.Is(err, ErrPeerFileSkippedOversized) {
							s.recordPeerFileOversizedSkip(base, lf.Path, lf.SHA256, lf.Deleted, time.Now())
							continue
						}
						results[i].err = fmt.Errorf("push %s: %w", lf.Path, err)
						continue
					}
					results[i].pushed = true
					results[i].conflict = conflict
				}
			}()
		}
		pushWG.Wait()
		for _, r := range results {
			if r.err != nil {
				fileErr = r.err
				return
			}
			if r.pushed {
				synced++
			}
			if r.conflict != "" {
				conflicts = append(conflicts, r.conflict)
			}
		}
	}()
	go func() {
		defer phaseWG.Done()
		peerKey := sanitizeHostTag(remoteManifest.HostID)
		if peerKey == "" {
			peerKey = sanitizeHostTag(base)
		}
		plock := s.peerPushLock(peerKey)
		plock.Lock()
		msgSynced, runSynced, sessSynced, deltaErr = s.pushDelta(ctx, cli, base, tok, remoteManifest.HostID)
		plock.Unlock()
	}()
	phaseWG.Wait()
	if fileErr != nil {
		s.recordErr(fileErr)
		return SyncSummary{}, fileErr
	}
	if deltaErr != nil {
		s.recordErr(deltaErr)
		return SyncSummary{}, fmt.Errorf("push delta: %w", deltaErr)
	}
	summary := SyncSummary{Direction: "push", PeerURL: sanitizePublicPeerURL(base), PortableBots: len(bundle.Bots), ConfigChanged: applyResp.Changed, FilesChecked: len(localManifest.Files), FilesSynced: synced, MessagesSynced: msgSynced, SessionsSynced: sessSynced, RoutineRunsSynced: runSynced, Conflicts: conflicts, CompletedAt: time.Now().UTC().Format(time.RFC3339)}
	s.recordSync(summary)
	return summary, nil
}
func (s *Syncer) pullDelta(ctx context.Context, cli *http.Client, base, tok, peerHost string) (int, int, int, int, error) {
	hostID, store := s.hostAndStore()
	if store == nil {
		return 0, 0, 0, 0, nil
	}
	peerKey := sanitizeHostTag(peerHost)
	if peerKey == "" {
		peerKey = sanitizeHostTag(base)
	}
	msgKey := "sync_cursor:pull_msg:" + peerKey
	runKey := "sync_cursor:pull_run:" + peerKey
	ackKey := "sync_cursor:pull_ack:" + peerKey
	sessKey := "sync_cursor:pull_session:" + peerKey
	var afterMsgID int64
	if raw := store.GetMeta(msgKey); raw != "" {
		if n, err := strconv.ParseInt(raw, 10, 64); err == nil && n > 0 {
			afterMsgID = n
		}
	}
	afterRunAt := store.GetMeta(runKey)
	afterAckAt := store.GetMeta(ackKey)
	afterSessionAt := store.GetMeta(sessKey)
	totalMsgs, totalRuns, totalAcks, totalSessions := 0, 0, 0, 0
	batchLimit := 1000
	for round := 0; round < 200; round++ {
		q := url.Values{}
		q.Set("afterMsgId", strconv.FormatInt(afterMsgID, 10))
		q.Set("limit", strconv.Itoa(batchLimit))
		if afterRunAt != "" {
			q.Set("afterRunAt", afterRunAt)
		}
		if afterAckAt != "" {
			q.Set("afterAckAt", afterAckAt)
		}
		q.Set("afterSessionAt", afterSessionAt)
		if strings.TrimSpace(hostID) != "" {
			q.Set("excludeOrigin", hostID)
		}
		var delta state.SyncDelta
		if err := s.doPeerJSON(ctx, cli, base, http.MethodGet, base+"/api/sync/delta?"+q.Encode(), tok, nil, &delta); err != nil {
			if errors.Is(err, errJSONResponseTooLarge) && batchLimit > 1 {
				batchLimit = max(1, batchLimit/2)
				continue
			}
			return totalMsgs, totalRuns, totalAcks, totalSessions, err
		}
		if len(delta.Sessions) > 0 {
			ins, err := store.ImportSessions(delta.Sessions)
			if err != nil {
				return totalMsgs, totalRuns, totalAcks, totalSessions, err
			}
			totalSessions += ins
		}
		if len(delta.Messages) > 0 {
			ins, err := store.ImportMessages(delta.Messages)
			if err != nil {
				return totalMsgs, totalRuns, totalAcks, totalSessions, err
			}
			totalMsgs += ins
		}
		if len(delta.RoutineRuns) > 0 {
			ins, err := store.ImportRoutineRuns(delta.RoutineRuns)
			if err != nil {
				return totalMsgs, totalRuns, totalAcks, totalSessions, err
			}
			totalRuns += ins
		}
		if len(delta.RoutineErrorAcks) > 0 {
			ins, err := store.ImportRoutineErrorAcks(delta.RoutineErrorAcks)
			if err != nil {
				return totalMsgs, totalRuns, totalAcks, totalSessions, err
			}
			totalAcks += ins
		}
		metaUpdates := make(map[string]string, 4)
		if delta.NextSessionCursor != "" && state.CompareSessionSyncCursor(delta.NextSessionCursor, afterSessionAt) > 0 {
			afterSessionAt = delta.NextSessionCursor
			metaUpdates[sessKey] = afterSessionAt
		}
		if delta.NextMsgCursor > afterMsgID {
			afterMsgID = delta.NextMsgCursor
			metaUpdates[msgKey] = strconv.FormatInt(afterMsgID, 10)
		}
		if delta.NextRunCursor != "" && state.CompareRoutineRunCursor(delta.NextRunCursor, afterRunAt) > 0 {
			afterRunAt = delta.NextRunCursor
			metaUpdates[runKey] = afterRunAt
		}
		if delta.NextAckCursor != "" && delta.NextAckCursor > afterAckAt {
			afterAckAt = delta.NextAckCursor
			metaUpdates[ackKey] = afterAckAt
		}
		if len(metaUpdates) > 0 {
			_ = store.SetMetaBatch(metaUpdates)
		}
		if len(delta.Messages) == 0 && len(delta.RoutineRuns) == 0 && len(delta.RoutineErrorAcks) == 0 && len(delta.Sessions) == 0 {
			break
		}
		if len(delta.Messages) < batchLimit && len(delta.RoutineRuns) < batchLimit && len(delta.RoutineErrorAcks) < batchLimit && len(delta.Sessions) < batchLimit {
			break
		}
	}
	return totalMsgs, totalRuns, totalAcks, totalSessions, nil
}
func mergeReferencedSessions(store *state.Store, exported []state.SyncSessionRow, msgs []state.SyncMessageRow) []state.SyncSessionRow {
	if store == nil || len(msgs) == 0 {
		return exported
	}
	have := make(map[string]bool, len(exported))
	for _, s := range exported {
		have[s.ID] = true
	}
	var missing []string
	for _, m := range msgs {
		if sid := strings.TrimSpace(m.SessionID); sid != "" && !have[sid] {
			have[sid] = true
			missing = append(missing, sid)
		}
	}
	if len(missing) == 0 {
		return exported
	}
	extra, err := store.ExportSessionsByIDs(missing)
	if err != nil || len(extra) == 0 {
		return exported
	}
	return append(exported, extra...)
}
func (s *Syncer) pushDelta(ctx context.Context, cli *http.Client, base, tok, peerHost string) (int, int, int, error) {
	_, store := s.hostAndStore()
	if store == nil {
		return 0, 0, 0, nil
	}
	peerKey := sanitizeHostTag(peerHost)
	if peerKey == "" {
		peerKey = sanitizeHostTag(base)
	}
	msgKey := "sync_cursor:push_msg:" + peerKey
	runKey := "sync_cursor:push_run:" + peerKey
	ackKey := "sync_cursor:push_ack:" + peerKey
	sessKey := "sync_cursor:push_session:" + peerKey
	var afterMsgID int64
	if raw := store.GetMeta(msgKey); raw != "" {
		if n, err := strconv.ParseInt(raw, 10, 64); err == nil && n > 0 {
			afterMsgID = n
		}
	}
	afterRunAt := store.GetMeta(runKey)
	afterAckAt := store.GetMeta(ackKey)
	afterSessionAt := store.GetMeta(sessKey)
	totalMsgs, totalRuns, totalSessions := 0, 0, 0
	const pushBatchLimit = 1000
	for round := 0; round < 50; round++ {
		msgs, nextMsg, err := store.ExportMessagesSinceExcludingOrigin(afterMsgID, pushBatchLimit, peerHost)
		if err != nil {
			return totalMsgs, totalRuns, totalSessions, err
		}
		runs, nextRun, err := store.ExportRoutineRunsSince(afterRunAt, pushBatchLimit)
		if err != nil {
			return totalMsgs, totalRuns, totalSessions, err
		}
		acks, nextAck, err := store.ExportRoutineErrorAcksSince(afterAckAt, pushBatchLimit)
		if err != nil {
			return totalMsgs, totalRuns, totalSessions, err
		}
		exportedSessions, nextSess, err := store.ExportSessionsSince(afterSessionAt, pushBatchLimit)
		if err != nil {
			return totalMsgs, totalRuns, totalSessions, err
		}
		sessions := mergeReferencedSessions(store, exportedSessions, msgs)
		if len(msgs) == 0 && len(runs) == 0 && len(acks) == 0 && len(sessions) == 0 {
			if nextMsg > afterMsgID {
				afterMsgID = nextMsg
				_ = store.SetMeta(msgKey, strconv.FormatInt(afterMsgID, 10))
			}
			break
		}
		delta := state.SyncDelta{Messages: msgs, NextMsgCursor: nextMsg, RoutineRuns: runs, NextRunCursor: nextRun, RoutineErrorAcks: acks, NextAckCursor: nextAck, Sessions: sessions, NextSessionCursor: nextSess}
		var resp struct {
			MessagesInserted    int `json:"messagesInserted"`
			RoutineRunsInserted int `json:"routineRunsInserted"`
			SessionsSynced      int `json:"sessionsSynced"`
		}
		if err := s.doPeerJSON(ctx, cli, base, http.MethodPost, base+"/api/sync/delta", tok, delta, &resp); err != nil {
			return totalMsgs, totalRuns, totalSessions, err
		}
		totalMsgs += resp.MessagesInserted
		totalRuns += resp.RoutineRunsInserted
		totalSessions += resp.SessionsSynced
		metaUpdates := make(map[string]string, 4)
		if nextMsg > afterMsgID {
			afterMsgID = nextMsg
			metaUpdates[msgKey] = strconv.FormatInt(afterMsgID, 10)
		}
		if nextRun != "" && state.CompareRoutineRunCursor(nextRun, afterRunAt) > 0 {
			afterRunAt = nextRun
			metaUpdates[runKey] = afterRunAt
		}
		if nextAck != "" && nextAck > afterAckAt {
			afterAckAt = nextAck
			metaUpdates[ackKey] = afterAckAt
		}
		if nextSess != "" && state.CompareSessionSyncCursor(nextSess, afterSessionAt) > 0 {
			afterSessionAt = nextSess
			metaUpdates[sessKey] = afterSessionAt
		}
		if len(metaUpdates) > 0 {
			_ = store.SetMetaBatch(metaUpdates)
		}
		if len(msgs) < pushBatchLimit && len(runs) < pushBatchLimit && len(acks) < pushBatchLimit && len(exportedSessions) < pushBatchLimit {
			break
		}
	}
	return totalMsgs, totalRuns, totalSessions, nil
}
func sanitizePublicPeerURL(raw string) string {
	clean := strings.TrimSpace(raw)
	if clean == "" {
		return ""
	}
	if u, err := url.Parse(clean); err == nil && u.Scheme != "" {
		u.User = nil
		u.Fragment = ""
		if u.RawFragment = ""; u.RawQuery != "" {
			q := u.Query()
			removed := false
			for k := range q {
				switch strings.ToLower(strings.TrimSpace(k)) {
				case "token", "access_token", "api_token", "apitoken", "secret":
					q.Del(k)
					removed = true
				}
			}
			if removed {
				u.RawQuery = q.Encode()
			}
		}
		clean = u.String()
	} else if idx := strings.IndexByte(clean, '#'); idx >= 0 {
		clean = clean[:idx]
	}
	return strings.TrimRight(strings.TrimSpace(clean), "/")
}
func normalizeOriginHost(scheme, host string) string {
	u := &url.URL{Scheme: strings.ToLower(scheme), Host: host}
	hostname := strings.ToLower(u.Hostname())
	port := u.Port()
	if (u.Scheme == "http" && port == "80") || (u.Scheme == "https" && port == "443") {
		port = ""
	}
	if port == "" {
		return hostname
	}
	if strings.Contains(hostname, ":") {
		return "[" + hostname + "]:" + port
	}
	return hostname + ":" + port
}
func samePeerOrigin(rawA, rawB string) bool {
	a := strings.TrimRight(strings.TrimSpace(rawA), "/")
	b := strings.TrimRight(strings.TrimSpace(rawB), "/")
	if a == "" || b == "" {
		return false
	}
	ua, errA := url.Parse(a)
	ub, errB := url.Parse(b)
	if errA != nil || errB != nil || ua.Scheme == "" || ub.Scheme == "" || ua.Host == "" || ub.Host == "" {
		return false
	}
	return strings.EqualFold(ua.Scheme, ub.Scheme) &&
		normalizeOriginHost(ua.Scheme, ua.Host) == normalizeOriginHost(ub.Scheme, ub.Host)
}
func (s *Syncer) resolvePeer(client *http.Client, peerBaseURL, peerToken string) (string, string, *http.Client) {
	rawBase := strings.TrimRight(strings.TrimSpace(peerBaseURL), "/")
	base := rawBase
	tok := strings.TrimSpace(peerToken)
	if sc := s.syncConfig(); sc != nil {
		cfgPeerURL := strings.TrimRight(strings.TrimSpace(sc.PeerURL), "/")
		if base == "" {
			base = cfgPeerURL
		}
		if tok == "" && (rawBase == "" || samePeerOrigin(rawBase, cfgPeerURL)) {
			tok = sc.PeerToken
		}
	}
	cli := client
	if cli == nil {
		cli = &http.Client{Timeout: 30 * time.Second}
	}
	return base, tok, cli
}
func (s *Syncer) recordSync(summary SyncSummary) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastSync = &summary
	s.lastError = ""
}
func (s *Syncer) recordErr(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		s.lastError = err.Error()
	}
}

const (
	maxJSONResponseBytes   = 32 * 1024 * 1024
	syncerGzipMinBodyBytes = 2048
)

var errJSONResponseTooLarge = errors.New("json response exceeds max size")

func (s *Syncer) peerSupportsGzip(base string) bool {
	if s == nil || base == "" {
		return false
	}
	s.mu.Lock()
	ok := s.peerGzipOK[base]
	s.mu.Unlock()
	return ok
}
func (s *Syncer) recordPeerGzip(base string, resp *http.Response) {
	if s == nil || base == "" || resp == nil {
		return
	}
	if strings.TrimSpace(resp.Header.Get("X-Pebble-Accept-Gzip")) != "1" {
		return
	}
	s.mu.Lock()
	if s.peerGzipOK == nil {
		s.peerGzipOK = make(map[string]bool)
	}
	s.peerGzipOK[base] = true
	s.mu.Unlock()
}

func (s *Syncer) isPeerFileOversizedSkipped(base, relPath, sha256 string, deleted bool, now time.Time) bool {
	if s == nil || base == "" || relPath == "" {
		return false
	}
	key := peerOversizedSkipKey{peerBase: base, relPath: relPath}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.peerOversizedSkip == nil {
		return false
	}
	entry, ok := s.peerOversizedSkip[key]
	if !ok {
		return false
	}
	if !now.Before(entry.expiresAt) || entry.deleted != deleted || entry.sha256 != sha256 {
		delete(s.peerOversizedSkip, key)
		return false
	}
	return true
}

func (s *Syncer) recordPeerFileOversizedSkip(base, relPath, sha256 string, deleted bool, now time.Time) {
	if s == nil || base == "" || relPath == "" {
		return
	}
	key := peerOversizedSkipKey{peerBase: base, relPath: relPath}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.peerOversizedSkip == nil {
		s.peerOversizedSkip = make(map[peerOversizedSkipKey]peerOversizedSkipEntry)
	}
	if _, exists := s.peerOversizedSkip[key]; !exists && len(s.peerOversizedSkip) >= peerOversizedSkipMaxEntries {
		for k, v := range s.peerOversizedSkip {
			if !now.Before(v.expiresAt) {
				delete(s.peerOversizedSkip, k)
			}
		}
		if len(s.peerOversizedSkip) >= peerOversizedSkipMaxEntries {
			var oldestKey peerOversizedSkipKey
			var oldestTime time.Time
			first := true
			for k, v := range s.peerOversizedSkip {
				if first || v.expiresAt.Before(oldestTime) {
					oldestKey = k
					oldestTime = v.expiresAt
					first = false
				}
			}
			if !first {
				delete(s.peerOversizedSkip, oldestKey)
			}
		}
	}
	s.peerOversizedSkip[key] = peerOversizedSkipEntry{
		sha256:    sha256,
		deleted:   deleted,
		expiresAt: now.Add(peerOversizedSkipTTL),
	}
}
var syncerGzipWriterPool = sync.Pool{
	New: func() any {
		gz, _ := gzip.NewWriterLevel(io.Discard, gzip.BestSpeed)
		return gz
	},
}

func maybeGzipBytes(raw []byte) ([]byte, bool) {
	if len(raw) < syncerGzipMinBodyBytes {
		return raw, false
	}
	var buf bytes.Buffer
	buf.Grow(len(raw) / 2)
	gz, _ := syncerGzipWriterPool.Get().(*gzip.Writer)
	if gz == nil {
		var err error
		gz, err = gzip.NewWriterLevel(&buf, gzip.BestSpeed)
		if err != nil {
			return raw, false
		}
	} else {
		gz.Reset(&buf)
	}
	_, wErr := gz.Write(raw)
	cErr := gz.Close()
	syncerGzipWriterPool.Put(gz)
	if wErr != nil || cErr != nil {
		return raw, false
	}
	if buf.Len() == 0 || buf.Len() >= len(raw) {
		return raw, false
	}
	return buf.Bytes(), true
}
func isSyncerPrecompressedPath(relPath string) bool {
	switch strings.ToLower(path.Ext(strings.TrimSpace(relPath))) {
	case ".png", ".jpg", ".jpeg", ".webp", ".gif", ".avif", ".heic", ".heif",
		".zip", ".gz", ".tgz", ".zst", ".zstd", ".bz2", ".xz", ".7z", ".rar", ".br", ".lz4",
		".mp4", ".mov", ".webm", ".mkv", ".avi", ".flv", ".f4v", ".ts", ".m4v", ".m4s", ".mpeg", ".mpg", ".3gp", ".wmv",
		".mp3", ".m4a", ".ogg", ".opus", ".flac", ".aac", ".wma", ".amr",
		".pdf", ".woff", ".woff2",
		".pptx", ".docx", ".xlsx", ".odt", ".ods", ".odp", ".epub",
		".apk", ".dmg", ".iso", ".deb", ".rpm", ".jar", ".whl":
		return true
	}
	return false
}
func (s *Syncer) doPeerJSON(ctx context.Context, cli *http.Client, base, method, targetURL, token string, body any, out any) error {
	return doJSONRequestWithOptions(ctx, cli, method, targetURL, token, body, out, s.peerSupportsGzip(base), func(resp *http.Response) {
		s.recordPeerGzip(base, resp)
	})
}
func doJSONRequest(ctx context.Context, cli *http.Client, method, targetURL, token string, body any, out any) error {
	return doJSONRequestWithOptions(ctx, cli, method, targetURL, token, body, out, false, nil)
}
func doJSONRequestWithOptions(ctx context.Context, cli *http.Client, method, targetURL, token string, body any, out any, compressBody bool, onResp func(*http.Response)) error {
	var bodyReader io.Reader
	var gzipped bool
	if body != nil {
		var raw []byte
		if rm, ok := body.(json.RawMessage); ok {
			raw = []byte(rm)
		} else {
			var err error
			raw, err = json.Marshal(body)
			if err != nil {
				return err
			}
		}
		if compressBody {
			raw, gzipped = maybeGzipBytes(raw)
		}
		bodyReader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, targetURL, bodyReader)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
		if gzipped {
			req.Header.Set("Content-Encoding", "gzip")
		}
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := cli.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if onResp != nil {
		onResp(resp)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxJSONResponseBytes+1))
	if err != nil {
		return err
	}
	if len(raw) > maxJSONResponseBytes {
		return fmt.Errorf("%w (%d bytes)", errJSONResponseTooLarge, maxJSONResponseBytes)
	}
	if resp.StatusCode >= 400 {
		return fmt.Errorf("http %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	if out != nil && len(raw) > 0 {
		return json.Unmarshal(raw, out)
	}
	return nil
}
func fetchPeerFile(ctx context.Context, cli *http.Client, base, token, relPath string) ([]byte, error) {
	u := base + "/api/sync/file?path=" + url.QueryEscape(relPath)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := cli.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("http %d: %s", resp.StatusCode, strings.TrimSpace(string(errBody)))
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, MaxSyncFileSize+1))
	if err != nil {
		return nil, err
	}
	if len(data) > MaxSyncFileSize {
		return nil, fmt.Errorf("file %q exceeds max sync size (%d bytes)", relPath, MaxSyncFileSize)
	}
	return data, nil
}
func pushPeerFile(ctx context.Context, cli *http.Client, base, token, hostID string, entry FileEntry, data []byte) (string, error) {
	return pushPeerFileWithGzip(ctx, cli, base, token, hostID, entry, data, false)
}
func pushPeerFileWithGzip(ctx context.Context, cli *http.Client, base, token, hostID string, entry FileEntry, data []byte, allowGzip bool) (string, error) {
	q := url.Values{}
	q.Set("path", entry.Path)
	q.Set("host", hostID)
	q.Set("mtime", strconv.FormatInt(entry.ModTimeUnix, 10))
	if entry.Deleted {
		q.Set("deleted", "1")
	}
	if entry.SHA256 != "" {
		q.Set("sha256", entry.SHA256)
	}
	if len(entry.VC) > 0 {
		q.Set("vc", entry.VC.MarshalJSONString())
	}
	u := base + "/api/sync/file?" + q.Encode()
	payload := data
	var gzipped bool
	if allowGzip && !entry.Deleted && !isSyncerPrecompressedPath(entry.Path) {
		payload, gzipped = maybeGzipBytes(data)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, u, bytes.NewReader(payload))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	if gzipped {
		req.Header.Set("Content-Encoding", "gzip")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := cli.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	if resp.StatusCode >= 400 {
		bodyStr := strings.TrimSpace(string(raw))
		if resp.StatusCode == http.StatusRequestEntityTooLarge ||
			strings.EqualFold(strings.TrimSpace(resp.Header.Get("X-Pebble-Sync-Skip")), "local_oversized") ||
			strings.Contains(strings.ToLower(bodyStr), "exceeds max sync size") {
			return "", fmt.Errorf("%w (http %d): %s", ErrPeerFileSkippedOversized, resp.StatusCode, bodyStr)
		}
		return "", fmt.Errorf("http %d: %s", resp.StatusCode, bodyStr)
	}
	var out struct {
		ConflictPath string `json:"conflictPath"`
	}
	_ = json.Unmarshal(raw, &out)
	return out.ConflictPath, nil
}
