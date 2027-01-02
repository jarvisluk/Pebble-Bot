package syncer

import (
	"bot-hub/internal/config"
	"bot-hub/internal/state"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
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
	"sync/atomic"
	"time"
	"cmp"
	"slices"
)

type SyncSummary struct {
	Direction                  string   `json:"direction"`
	PeerURL                    string   `json:"peerUrl,omitempty"`
	PortableBots               int      `json:"portableBots"`
	ConfigChanged              bool     `json:"configChanged"`
	FilesChecked               int      `json:"filesChecked"`
	FilesSynced                int      `json:"filesSynced"`
	MessagesSynced             int      `json:"messagesSynced"`
	SessionsSynced             int      `json:"sessionsSynced,omitempty"`
	RoutineRunsSynced          int      `json:"routineRunsSynced"`
	RoutineAcksSynced          int      `json:"routineAcksSynced,omitempty"`
	CacheWindowProfilesUpdated int      `json:"cacheWindowProfilesUpdated,omitempty"`
	Conflicts                  []string `json:"conflicts,omitempty"`
	CompletedAt                string   `json:"completedAt"`
}
// SyncOptions controls which data planes an HTTP syncer operation transfers.
// When Mesh sync has already succeeded for a peer, callers set SkipMedia and
// SkipMessages so HTTP syncer complements Mesh with portable config, workspace
// files, sessions, routine runs, and routine error acks without duplicating
// message or media transfers.
type SyncOptions struct {
	SkipPortable bool
	SkipMedia    bool
	SkipMessages bool
	SkipDelta    bool
}

type PullOptions = SyncOptions
type PeerSyncMetrics struct {
	PeerKey             string `json:"peerKey"`
	PeerURL             string `json:"peerUrl,omitempty"`
	LastSuccessAt       string `json:"lastSuccessAt,omitempty"`
	LastAttemptAt       string `json:"lastAttemptAt,omitempty"`
	LastError           string `json:"lastError,omitempty"`
	SyncLagMs           int64  `json:"syncLagMs"`
	CursorLagCount      int64  `json:"cursorLagCount"`
	ConsecutiveFailures int    `json:"consecutiveFailures"`
	TotalFailures       uint64 `json:"totalFailures"`
	TotalSuccesses      uint64 `json:"totalSuccesses"`
}

type peerSyncMetricState struct {
	peerURL             string
	firstAttemptAt      time.Time
	lastAttemptAt       time.Time
	lastSuccessAt       time.Time
	lastError           string
	consecutiveFailures int
	totalFailures       uint64
	totalSuccesses      uint64
}

type SyncStatus struct {
	HostID              string            `json:"hostId"`
	Role                string            `json:"role"`
	PeerURL             string            `json:"peerUrl,omitempty"`
	GitEnabled          bool              `json:"gitEnabled"`
	WebDAVEnabled       bool              `json:"webdavEnabled"`
	WebDAVPrefix        string            `json:"webdavPrefix,omitempty"`
	WebDAVReadOnly      bool              `json:"webdavReadOnly"`
	LastSync            *SyncSummary      `json:"lastSync,omitempty"`
	LastCheckpoint      string            `json:"lastCheckpoint,omitempty"`
	LastCheckpointOK    bool              `json:"lastCheckpointOk,omitempty"`
	LastError           string            `json:"lastError,omitempty"`
	UnresolvedConflicts int               `json:"unresolvedConflicts"`
	Peers               []PeerSyncMetrics `json:"peers,omitempty"`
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

type manifestFastPair struct {
	projectRoot  string
	withMedia    manifestCacheEntry
	withoutMedia manifestCacheEntry
}

type fileHashCacheEntry struct {
	size      int64
	mtimeUnix int64
	sha256    string
}

type peerManifestCacheKey struct {
	base         string
	includeMedia bool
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
	peerPullMu map[string]*sync.Mutex
	peerGzipOK                    map[string]bool
	oversizedMu                   sync.RWMutex
	peerOversizedSkip             map[peerOversizedSkipKey]peerOversizedSkipEntry
	peerManifestCache             map[peerManifestCacheKey]peerManifestCacheEntry
	peerPortableCache             map[string]peerPortableCacheEntry
	lastAppliedRemotePortableETag map[string]string
	peerLastPushedPortableHash    map[string]string
	manifestMu                    sync.RWMutex
	manifestFast                  atomic.Pointer[manifestFastPair]
	manifestFlight                map[manifestCacheKey]*manifestFlightCall
	manifestCache                 map[manifestCacheKey]manifestCacheEntry
	manifestCacheGen              uint64
	manifestCacheTTL              time.Duration
	manifestStaleTTL              time.Duration
	dirCache                      *manifestDirCache
	fileHashMu                    sync.RWMutex
	fileHashCache     map[string]fileHashCacheEntry
	portableFlightMu  sync.Mutex
	portableFlight    *portableExportFlightCall
	fileSyncMu        sync.Mutex
	glueSyncedOnce    bool
	applyPortableFn                ApplyPortableFunc
	exportPortableFn               ExportPortableFunc
	syncConfigFn                   func() *config.SyncConfig
	onCacheWindowProfilesUpdatedFn func()
	onBotReadStatesUpdatedFn       func(botIDs []string)
	onComposerPredictionsSync       func([]state.ComposerPredictionRecord)
	onPinnedArtifactsUpdatedFn      func(botIDs []string)
	onConflictResolutionsSyncedFn   func([]state.SyncConflict)
	onFilesSyncedFn                 func(paths []string)
	onMessagesSyncedFn             func(count int)
	lastSync                       *SyncSummary
	lastCheckpoint                 string
	lastCheckpointOK               bool
	lastError                      string
	peerMetrics                    map[string]*peerSyncMetricState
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
		if cfg != nil && strings.TrimSpace(cfg.ProjectRoot) != "" {
			ReconcileManagedWorkspaceArtifacts(cfg.ProjectRoot, host, store)
		}
	}
	return &Syncer{cfg: cfg, store: store, hostID: host, dirCache: newManifestDirCache()}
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
func (s *Syncer) SetOnComposerPredictionsSynced(fn func([]state.ComposerPredictionRecord)) {
	s.mu.Lock()
	s.onComposerPredictionsSync = fn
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
func (s *Syncer) SetOnCacheWindowProfilesUpdatedFunc(fn func()) {
	s.mu.Lock()
	s.onCacheWindowProfilesUpdatedFn = fn
	s.mu.Unlock()
}
func (s *Syncer) notifyCacheWindowProfilesUpdated() {
	s.mu.Lock()
	fn := s.onCacheWindowProfilesUpdatedFn
	s.mu.Unlock()
	if fn != nil {
		fn()
	}
}
func (s *Syncer) SetOnBotReadStatesUpdatedFunc(fn func(botIDs []string)) {
	s.mu.Lock()
	s.onBotReadStatesUpdatedFn = fn
	s.mu.Unlock()
}
func (s *Syncer) notifyBotReadStatesUpdated(botIDs []string) {
	if len(botIDs) == 0 {
		return
	}
	s.mu.Lock()
	fn := s.onBotReadStatesUpdatedFn
	s.mu.Unlock()
	if fn != nil {
		fn(botIDs)
	}
}
func (s *Syncer) SetOnPinnedArtifactsUpdatedFunc(fn func(botIDs []string)) {
	s.mu.Lock()
	s.onPinnedArtifactsUpdatedFn = fn
	s.mu.Unlock()
}
func (s *Syncer) notifyPinnedArtifactsUpdated(botIDs []string) {
	if len(botIDs) == 0 {
		return
	}
	s.mu.Lock()
	fn := s.onPinnedArtifactsUpdatedFn
	s.mu.Unlock()
	if fn != nil {
		fn(botIDs)
	}
}
func (s *Syncer) SetOnConflictResolutionsSyncedFunc(fn func([]state.SyncConflict)) {
	s.mu.Lock()
	s.onConflictResolutionsSyncedFn = fn
	s.mu.Unlock()
}
func (s *Syncer) notifyConflictResolutionsSynced(resolved []state.SyncConflict) {
	if len(resolved) == 0 {
		return
	}
	s.mu.Lock()
	fn := s.onConflictResolutionsSyncedFn
	s.mu.Unlock()
	if fn != nil {
		fn(resolved)
	}
}
func (s *Syncer) SetOnFilesSyncedFunc(fn func(paths []string)) {
	s.mu.Lock()
	s.onFilesSyncedFn = fn
	s.mu.Unlock()
}
func (s *Syncer) notifyFilesSynced(paths []string) {
	if len(paths) == 0 {
		return
	}
	s.mu.Lock()
	fn := s.onFilesSyncedFn
	s.mu.Unlock()
	if fn != nil {
		fn(paths)
	}
}
func (s *Syncer) SetOnMessagesSyncedFunc(fn func(count int)) {
	s.mu.Lock()
	s.onMessagesSyncedFn = fn
	s.mu.Unlock()
}
func (s *Syncer) notifyMessagesSynced(count int) {
	if count <= 0 {
		return
	}
	s.mu.Lock()
	fn := s.onMessagesSyncedFn
	s.mu.Unlock()
	if fn != nil {
		fn(count)
	}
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
func (s *Syncer) syncManifestFastLocked(projectRoot string) {
	if s.manifestCache == nil || projectRoot == "" {
		s.manifestFast.Store(nil)
		return
	}
	wm := s.manifestCache[manifestCacheKey{projectRoot: projectRoot, includeMedia: true}]
	wo := s.manifestCache[manifestCacheKey{projectRoot: projectRoot, includeMedia: false}]
	if wm.snap == nil && wo.snap == nil {
		s.manifestFast.Store(nil)
		return
	}
	s.manifestFast.Store(&manifestFastPair{
		projectRoot:  projectRoot,
		withMedia:    wm,
		withoutMedia: wo,
	})
}

func (s *Syncer) InvalidateManifestCache() {
	if s == nil {
		return
	}
	s.manifestMu.Lock()
	s.manifestCache = nil
	s.manifestFast.Store(nil)
	s.manifestCacheGen++
	s.manifestMu.Unlock()
}

func (s *Syncer) manifestDirCache() *manifestDirCache {
	if s == nil {
		return defaultManifestDirCache
	}
	s.manifestMu.RLock()
	dc := s.dirCache
	s.manifestMu.RUnlock()
	if dc != nil {
		return dc
	}
	s.manifestMu.Lock()
	if s.dirCache == nil {
		s.dirCache = newManifestDirCache()
	}
	dc = s.dirCache
	s.manifestMu.Unlock()
	return dc
}

// PatchManifestEntry incrementally updates any warm cached ManifestSnapshot for
// projectRoot with a single known FileEntry write/tombstone (e.g. PUT /api/sync/file)
// in O(N) memory without wiping the cache or triggering a multi-second recursive
// filesystem walk. Returns true if at least one cached snapshot was patched.
func (s *Syncer) PatchManifestEntry(projectRoot string, entry FileEntry) bool {
	if s == nil || projectRoot == "" || entry.Path == "" {
		return false
	}
	now := time.Now()
	isMedia := strings.HasPrefix(entry.Path, mediaRelPrefix)

	s.manifestMu.Lock()
	if s.manifestCache == nil {
		s.manifestMu.Unlock()
		return false
	}
	freshTTL, staleTTL := s.manifestTTLsLocked()
	var staleUntil time.Time
	if staleTTL > 0 {
		staleUntil = now.Add(freshTTL + staleTTL)
	}
	patchedAny := false
	for _, incMedia := range []bool{true, false} {
		key := manifestCacheKey{projectRoot: projectRoot, includeMedia: incMedia}
		ent, ok := s.manifestCache[key]
		if !ok || ent.snap == nil || ent.snap.Manifest == nil {
			continue
		}
		if !ent.staleUntil.IsZero() && !now.Before(ent.staleUntil) {
			continue
		}
		if isMedia && !incMedia {
			patchedAny = true
			continue
		}
		src := ent.snap.Manifest
		idx, found := slices.BinarySearchFunc(src.Files, entry.Path, func(a FileEntry, target string) int {
			return cmp.Compare(a.Path, target)
		})
		var nextFiles []FileEntry
		if found {
			nextFiles = make([]FileEntry, len(src.Files))
			copy(nextFiles, src.Files)
			nextFiles[idx] = entry
		} else {
			nextFiles = make([]FileEntry, len(src.Files)+1)
			copy(nextFiles[:idx], src.Files[:idx])
			nextFiles[idx] = entry
			copy(nextFiles[idx+1:], src.Files[idx:])
		}
		nextSnap := NewManifestSnapshot(&Manifest{
			HostID:      src.HostID,
			GeneratedAt: now.UTC().Format(time.RFC3339),
			Files:       nextFiles,
		})
		s.manifestCache[key] = manifestCacheEntry{
			snap:       nextSnap,
			expiresAt:  now.Add(freshTTL),
			staleUntil: staleUntil,
		}
		patchedAny = true
	}
	if patchedAny {
		s.manifestCacheGen++
		s.syncManifestFastLocked(projectRoot)
	}
	s.manifestMu.Unlock()

	if patchedAny && !entry.Deleted && entry.SHA256 != "" {
		s.storeFileHash(entry.Path, entry.Size, entry.ModTimeUnix, entry.SHA256)
	}
	return patchedAny
}

func (s *Syncer) manifestTTLsLocked() (freshTTL, staleTTL time.Duration) {
	if s.manifestCacheTTL > 0 {
		return s.manifestCacheTTL, s.manifestStaleTTL
	}
	return defaultManifestCacheTTL, defaultManifestStaleTTL
}

func (s *Syncer) seedFileHashCache(m *Manifest) {
	if m == nil || len(m.Files) == 0 {
		return
	}
	safeMTimeUnix := time.Now().Unix() - 1
	s.fileHashMu.Lock()
	if s.fileHashCache == nil || len(s.fileHashCache)+len(m.Files) > fileHashCacheMaxEntries {
		capHint := len(m.Files)
		if capHint > fileHashCacheMaxEntries {
			capHint = fileHashCacheMaxEntries
		}
		s.fileHashCache = make(map[string]fileHashCacheEntry, capHint)
	}
	for i := range m.Files {
		f := &m.Files[i]
		if f.Deleted || f.SHA256 == "" || f.ModTimeUnix >= safeMTimeUnix {
			delete(s.fileHashCache, f.Path)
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
	s.fileHashMu.Unlock()
}

func (s *Syncer) lookupFileHash(rel string, size, mtimeUnix int64) (string, bool) {
	s.fileHashMu.RLock()
	ent, ok := s.fileHashCache[rel]
	s.fileHashMu.RUnlock()
	if ok && ent.size == size && ent.mtimeUnix == mtimeUnix && ent.sha256 != "" {
		return ent.sha256, true
	}
	return "", false
}

func (s *Syncer) storeFileHash(rel string, size, mtimeUnix int64, sha string) {
	if rel == "" || sha == "" {
		return
	}
	if mtimeUnix >= time.Now().Unix()-1 {
		s.fileHashMu.Lock()
		delete(s.fileHashCache, rel)
		s.fileHashMu.Unlock()
		return
	}
	s.fileHashMu.Lock()
	if s.fileHashCache == nil {
		s.fileHashCache = make(map[string]fileHashCacheEntry, 256)
	} else if _, exists := s.fileHashCache[rel]; !exists && len(s.fileHashCache) >= fileHashCacheMaxEntries {
		// Evict a bounded batch (~1/8) instead of wiping the entire cache cliff.
		evict := fileHashCacheMaxEntries / 8
		if evict < 1 {
			evict = 1
		}
		for k := range s.fileHashCache {
			delete(s.fileHashCache, k)
			evict--
			if evict <= 0 {
				break
			}
		}
	}
	s.fileHashCache[rel] = fileHashCacheEntry{
		size:      size,
		mtimeUnix: mtimeUnix,
		sha256:    sha,
	}
	s.fileHashMu.Unlock()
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

// ApplyRemoteFileEntryVerified serializes incoming remote file writes against
// concurrent PUT /api/sync/file handlers and PullFromPeer apply batches on the
// same Syncer instance, preventing vector-clock regressions and lost updates.
func (s *Syncer) ApplyRemoteFileEntryVerified(
	projectRoot string,
	store *state.Store,
	remote FileEntry,
	data []byte,
	verifiedSHA256 string,
) (applied bool, conflictPath string, err error) {
	if s == nil {
		return ApplyRemoteFileEntryVerified(projectRoot, "", store, remote, data, verifiedSHA256)
	}
	hostID := s.HostID()
	s.fileSyncMu.Lock()
	defer s.fileSyncMu.Unlock()
	return ApplyRemoteFileEntryVerified(projectRoot, hostID, store, remote, data, verifiedSHA256)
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
	if err == nil {
		if sh := stablePortablePushKey(bundle); sh != "" {
			etag = `W/"` + sh + `"`
		}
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

func (s *Syncer) finishManifestFlight(
	key manifestCacheKey,
	projectRoot, hostID string,
	store *state.Store,
	includeMedia bool,
	call *manifestFlightCall,
	startGen uint64,
	freshTTL, staleTTL time.Duration,
) (*ManifestSnapshot, error) {
	m, err := buildManifestWithStoreAndCache(projectRoot, hostID, store, includeMedia, s.lookupFileHash, s.manifestDirCache())
	var snap *ManifestSnapshot
	if err == nil && m != nil {
		snap = NewManifestSnapshot(m)
	}
	call.snap, call.err = snap, err

	shouldSeed := false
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
		s.syncManifestFastLocked(projectRoot)
		shouldSeed = true
	}
	s.manifestMu.Unlock()
	close(call.done)
	if shouldSeed {
		s.seedFileHashCache(snap.Manifest)
	}
	return snap, err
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
		_, _ = s.finishManifestFlight(key, projectRoot, hostID, store, includeMedia, call, startGen, freshTTL, staleTTL)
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

	// Lock-free atomic fast path for steady-state warm & SWR hits.
	if pair := s.manifestFast.Load(); pair != nil && pair.projectRoot == projectRoot {
		cached := pair.withoutMedia
		if includeMedia {
			cached = pair.withMedia
		}
		if cached.snap != nil {
			if now.Before(cached.expiresAt) {
				return cached.snap, nil
			}
			if !cached.staleUntil.IsZero() && now.Before(cached.staleUntil) {
				s.triggerManifestRefreshAsync(key, projectRoot, store, includeMedia)
				return cached.snap, nil
			}
		}
	}

	// Fallback RLock path (e.g. secondary projectRoot).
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
				s.syncManifestFastLocked(projectRoot)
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

	return s.finishManifestFlight(key, projectRoot, hostID, store, includeMedia, call, startGen, freshTTL, staleTTL)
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

	snap, err := s.finishManifestFlight(key, projectRoot, hostID, store, includeMedia, call, startGen, freshTTL, staleTTL)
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

func (s *Syncer) fetchPeerManifest(ctx context.Context, cli *http.Client, base, token string, includeMedia bool) (Manifest, error) {
	targetURL := base + "/api/sync/manifest"
	if includeMedia {
		targetURL += "?media=1"
	}
	cacheKey := peerManifestCacheKey{base: base, includeMedia: includeMedia}
	s.mu.Lock()
	cached, hasCached := s.peerManifestCache[cacheKey]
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
				s.peerManifestCache = make(map[peerManifestCacheKey]peerManifestCacheEntry)
			}
			cached.etag = etag
			s.peerManifestCache[cacheKey] = cached
			s.mu.Unlock()
		}
		return cached.manifest, nil
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return Manifest{}, fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	raw, pb, tooLarge, err := readBoundedBodyPooled(resp.Body, resp.ContentLength, maxJSONResponseBytes)
	defer putSyncerBodyBuf(pb)
	if err != nil {
		return Manifest{}, err
	}
	if tooLarge {
		return Manifest{}, fmt.Errorf("%w (%d bytes)", errJSONResponseTooLarge, maxJSONResponseBytes)
	}
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return Manifest{}, err
	}
	if !includeMedia {
		if filtered := filterManifestExcludeMedia(&m); filtered != nil {
			m = *filtered
		}
	}
	if etag := strings.TrimSpace(resp.Header.Get("ETag")); etag != "" {
		s.mu.Lock()
		if s.peerManifestCache == nil || len(s.peerManifestCache) >= peerManifestCacheMaxPeers {
			s.peerManifestCache = make(map[peerManifestCacheKey]peerManifestCacheEntry)
		}
		s.peerManifestCache[cacheKey] = peerManifestCacheEntry{etag: etag, manifest: m}
		s.mu.Unlock()
	}
	return m, nil
}

func (s *Syncer) fetchPeerPortable(ctx context.Context, cli *http.Client, base, token string) (config.PortableBundle, bool, error) {
	bundle, _, notMod, err := s.fetchPeerPortableWithETag(ctx, cli, base, token)
	return bundle, notMod, err
}

func (s *Syncer) fetchPeerPortableWithETag(ctx context.Context, cli *http.Client, base, token string) (config.PortableBundle, string, bool, error) {
	targetURL := base + "/api/sync/portable"
	s.mu.Lock()
	cached, hasCached := s.peerPortableCache[base]
	s.mu.Unlock()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return config.PortableBundle{}, "", false, err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if hasCached && cached.etag != "" {
		req.Header.Set("If-None-Match", cached.etag)
	}
	resp, err := cli.Do(req)
	if err != nil {
		return config.PortableBundle{}, "", false, err
	}
	defer resp.Body.Close()
	s.recordPeerGzip(base, resp)

	if resp.StatusCode == http.StatusNotModified && hasCached {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		etag := cached.etag
		if respETag := strings.TrimSpace(resp.Header.Get("ETag")); respETag != "" && respETag != cached.etag {
			etag = respETag
			s.mu.Lock()
			if s.peerPortableCache == nil {
				s.peerPortableCache = make(map[string]peerPortableCacheEntry)
			}
			cached.etag = respETag
			s.peerPortableCache[base] = cached
			s.mu.Unlock()
		}
		return cached.bundle, etag, true, nil
	}
	raw, pb, tooLarge, err := readBoundedBodyPooled(resp.Body, resp.ContentLength, maxJSONResponseBytes)
	defer putSyncerBodyBuf(pb)
	if err != nil {
		return config.PortableBundle{}, "", false, err
	}
	if tooLarge {
		return config.PortableBundle{}, "", false, fmt.Errorf("%w (%d bytes)", errJSONResponseTooLarge, maxJSONResponseBytes)
	}
	if resp.StatusCode >= 400 {
		return config.PortableBundle{}, "", false, fmt.Errorf("http %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var bundle config.PortableBundle
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &bundle); err != nil {
			return config.PortableBundle{}, "", false, err
		}
	}
	etag := strings.TrimSpace(resp.Header.Get("ETag"))
	if etag != "" {
		s.mu.Lock()
		if s.peerPortableCache == nil || len(s.peerPortableCache) >= peerPortableCacheMaxPeers {
			s.peerPortableCache = make(map[string]peerPortableCacheEntry)
		}
		s.peerPortableCache[base] = peerPortableCacheEntry{etag: etag, bundle: bundle}
		s.mu.Unlock()
	}
	return bundle, etag, false, nil
}

func (s *Syncer) canSkipApplyRemotePortable(peerKey, etag string) bool {
	if s == nil || peerKey == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.glueSyncedOnce {
		return false
	}
	if etag == "" {
		return false
	}
	return s.lastAppliedRemotePortableETag[peerKey] == etag
}

func (s *Syncer) recordAppliedRemotePortableETag(peerKey, etag string) {
	if s == nil || peerKey == "" || etag == "" {
		return
	}
	s.mu.Lock()
	if s.lastAppliedRemotePortableETag == nil || len(s.lastAppliedRemotePortableETag) >= peerPortableCacheMaxPeers {
		s.lastAppliedRemotePortableETag = make(map[string]string)
	}
	s.lastAppliedRemotePortableETag[peerKey] = etag
	s.mu.Unlock()
}

var syncerPortableHashBufPool = sync.Pool{
	New: func() any {
		b := new(bytes.Buffer)
		b.Grow(4096)
		return b
	},
}

func computeStablePortableHash(bundle config.PortableBundle) string {
	// Zero out volatile export-envelope fields (UpdatedAt is stamped with
	// time.Now() on every ExportPortable call, and bots without a persisted
	// UpdatedAt inherit that same timestamp, which would otherwise bust ETags
	// and push-skip caches across every 1-second boundary).
	envelopeUpdatedAt := bundle.UpdatedAt
	bundle.UpdatedAt = ""
	bundle.ContentHash = ""
	if envelopeUpdatedAt != "" && len(bundle.Bots) > 0 {
		var copied bool
		for i := range bundle.Bots {
			if bundle.Bots[i].UpdatedAt == envelopeUpdatedAt {
				if !copied {
					bots := make([]config.PortableBotConfig, len(bundle.Bots))
					copy(bots, bundle.Bots)
					bundle.Bots = bots
					copied = true
				}
				bundle.Bots[i].UpdatedAt = ""
			}
		}
	}
	buf := syncerPortableHashBufPool.Get().(*bytes.Buffer)
	buf.Reset()
	enc := json.NewEncoder(buf)
	err := enc.Encode(bundle)
	if err != nil {
		if buf.Cap() <= 1<<20 {
			syncerPortableHashBufPool.Put(buf)
		}
		return ""
	}
	raw := buf.Bytes()
	if len(raw) > 0 && raw[len(raw)-1] == '\n' {
		raw = raw[:len(raw)-1]
	}
	sum := sha256.Sum256(raw)
	if buf.Cap() <= 1<<20 {
		syncerPortableHashBufPool.Put(buf)
	}
	return hex.EncodeToString(sum[:16])
}

func stablePortablePushKey(bundle config.PortableBundle) string {
	if strings.TrimSpace(bundle.ContentHash) == "" {
		return ""
	}
	if h := computeStablePortableHash(bundle); h != "" {
		return h
	}
	return strings.TrimSpace(bundle.ContentHash)
}

func (s *Syncer) hasPushedPortableHash(peerKey, contentHash string) bool {
	if s == nil || peerKey == "" || contentHash == "" {
		return false
	}
	s.mu.Lock()
	ok := s.peerLastPushedPortableHash[peerKey] == contentHash
	s.mu.Unlock()
	return ok
}

func (s *Syncer) recordPushedPortableHash(peerKey, contentHash string) {
	if s == nil || peerKey == "" || contentHash == "" {
		return
	}
	s.mu.Lock()
	if s.peerLastPushedPortableHash == nil || len(s.peerLastPushedPortableHash) >= peerPortableCacheMaxPeers {
		s.peerLastPushedPortableHash = make(map[string]string)
	}
	s.peerLastPushedPortableHash[peerKey] = contentHash
	s.mu.Unlock()
}
func (s *Syncer) Status() SyncStatus {
	sc := s.syncConfig()
	now := time.Now().UTC()
	s.mu.Lock()
	st := SyncStatus{HostID: s.hostID, Role: sc.EffectiveRole(), GitEnabled: sc.GitEnabled(), WebDAVEnabled: sc.WebDAVEnabled(), WebDAVReadOnly: sc.WebDAVReadOnly(), LastSync: s.lastSync, LastCheckpoint: s.lastCheckpoint, LastCheckpointOK: s.lastCheckpointOK, LastError: s.lastError}
	if sc != nil {
		if st.PeerURL = sanitizePublicPeerURL(sc.PeerURL); sc.WebDAV != nil && sc.WebDAV.Enabled {
			st.WebDAVPrefix = sc.WebDAV.EffectivePrefix()
		}
	}
	store := s.store
	peerCopy := make(map[string]peerSyncMetricState, len(s.peerMetrics))
	for k, v := range s.peerMetrics {
		if v != nil {
			peerCopy[k] = *v
		}
	}
	s.mu.Unlock()

	var maxRowID int64
	if store != nil {
		if conflicts, err := store.ListSyncConflicts(false); err == nil {
			st.UnresolvedConflicts = len(conflicts)
		}
		maxRowID = store.MaxMessageRowID()
	}

	// Ensure configured peers appear even before the first sync attempt.
	if sc != nil {
		for _, p := range sc.Peers {
			pk := sanitizeHostTag(p.ID)
			if pk == "" {
				pk = sanitizeHostTag(p.URL)
			}
			if pk == "" {
				continue
			}
			if _, exists := peerCopy[pk]; !exists {
				peerCopy[pk] = peerSyncMetricState{peerURL: sanitizePublicPeerURL(p.URL)}
			}
		}
	}

	if len(peerCopy) > 0 {
		peers := make([]PeerSyncMetrics, 0, len(peerCopy))
		for pk, ps := range peerCopy {
			m := PeerSyncMetrics{
				PeerKey:             pk,
				PeerURL:             ps.peerURL,
				LastError:           ps.lastError,
				ConsecutiveFailures: ps.consecutiveFailures,
				TotalFailures:       ps.totalFailures,
				TotalSuccesses:      ps.totalSuccesses,
			}
			if !ps.lastSuccessAt.IsZero() {
				m.LastSuccessAt = ps.lastSuccessAt.Format(time.RFC3339)
				if lag := now.Sub(ps.lastSuccessAt).Milliseconds(); lag > 0 {
					m.SyncLagMs = lag
				}
			} else if !ps.firstAttemptAt.IsZero() {
				if lag := now.Sub(ps.firstAttemptAt).Milliseconds(); lag > 0 {
					m.SyncLagMs = lag
				}
			}
			if !ps.lastAttemptAt.IsZero() {
				m.LastAttemptAt = ps.lastAttemptAt.Format(time.RFC3339)
			}
			if store != nil && maxRowID > 0 {
				if raw := store.GetMeta("sync_cursor:push_msg:" + pk); raw != "" {
					if cur, err := strconv.ParseInt(raw, 10, 64); err == nil && maxRowID > cur {
						m.CursorLagCount = maxRowID - cur
					}
				}
			}
			peers = append(peers, m)
		}
		slices.SortFunc(peers, func(a, b PeerSyncMetrics) int {
			return cmp.Compare(a.PeerKey, b.PeerKey)
		})
		st.Peers = peers
	}
	return st
}

func (s *Syncer) recordPeerSyncOutcome(peerKey, peerURL string, err error) {
	if s == nil {
		return
	}
	pk := strings.TrimSpace(peerKey)
	if pk == "" {
		return
	}
	now := time.Now().UTC()
	s.mu.Lock()
	if s.peerMetrics == nil {
		s.peerMetrics = make(map[string]*peerSyncMetricState)
	}
	st, ok := s.peerMetrics[pk]
	if !ok {
		st = &peerSyncMetricState{firstAttemptAt: now}
		s.peerMetrics[pk] = st
	}
	if pub := sanitizePublicPeerURL(peerURL); pub != "" {
		st.peerURL = pub
	}
	st.lastAttemptAt = now
	if err != nil {
		st.consecutiveFailures++
		st.totalFailures++
		st.lastError = err.Error()
	} else {
		st.consecutiveFailures = 0
		st.totalSuccesses++
		st.lastSuccessAt = now
		st.lastError = ""
	}
	s.mu.Unlock()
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
	return s.PullFromPeerWithOptions(ctx, client, peerBaseURL, peerToken, SyncOptions{})
}
func (s *Syncer) PullFromPeerWithOptions(ctx context.Context, client *http.Client, peerBaseURL, peerToken string, opts SyncOptions) (retSummary SyncSummary, retErr error) {
	if s.cfg == nil {
		return SyncSummary{}, errors.New("syncer config is nil")
	}
	base, tok, cli := s.resolvePeer(client, peerBaseURL, peerToken)
	if base == "" {
		return SyncSummary{}, errors.New("peerUrl is required")
	}
	peerKey := sanitizeHostTag(base)
	defer func() {
		s.recordPeerSyncOutcome(peerKey, base, retErr)
	}()
	pullLock := s.peerPullLock(peerKey)
	pullLock.Lock()
	defer pullLock.Unlock()
	includeMedia := !opts.SkipMedia
	var (
		bundle         config.PortableBundle
		portableETag   string
		portableNotMod bool
		changed        bool
		cfgSnap        *config.HubConfig
		remoteManifest Manifest
		portableErr    error
		manifestErr    error
	)
	fetchCtx, cancelFetch := context.WithCancel(ctx)
	defer cancelFetch()
	var (
		fetchWG      sync.WaitGroup
		firstErrMu   sync.Mutex
		firstFetchOp string
		firstFetchEr error
	)
	recordFetchErr := func(op string, err error) {
		if err == nil {
			return
		}
		firstErrMu.Lock()
		if firstFetchEr == nil {
			firstFetchOp = op
			firstFetchEr = err
		}
		firstErrMu.Unlock()
		cancelFetch()
	}
	if !opts.SkipPortable {
		fetchWG.Add(1)
		go func() {
			defer fetchWG.Done()
			bundle, portableETag, portableNotMod, portableErr = s.fetchPeerPortableWithETag(fetchCtx, cli, base, tok)
			recordFetchErr("fetch peer portable config", portableErr)
		}()
	}
	fetchWG.Add(1)
	go func() {
		defer fetchWG.Done()
		remoteManifest, manifestErr = s.fetchPeerManifest(fetchCtx, cli, base, tok, includeMedia)
		recordFetchErr("fetch peer manifest", manifestErr)
	}()
	fetchWG.Wait()
	if firstFetchEr != nil && firstFetchOp == "fetch peer manifest" && errors.Is(portableErr, context.Canceled) {
		s.recordErr(manifestErr)
		return SyncSummary{}, fmt.Errorf("fetch peer manifest: %w", manifestErr)
	}
	if portableErr != nil {
		s.recordErr(portableErr)
		return SyncSummary{}, fmt.Errorf("fetch peer portable config: %w", portableErr)
	}
	if !opts.SkipPortable {
		if !(portableNotMod && s.canSkipApplyRemotePortable(peerKey, portableETag)) {
			var err error
			if changed, _, _, cfgSnap, err = s.applyPortable(bundle); err != nil {
				s.recordErr(err)
				return SyncSummary{}, fmt.Errorf("apply portable config: %w", err)
			}
			s.recordAppliedRemotePortableETag(peerKey, portableETag)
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
		msgSynced           int
		runSynced           int
		ackSynced           int
		sessSynced          int
		cacheProfilesSynced int
		deltaErr            error
	)
	var phaseWG sync.WaitGroup
	phaseWG.Add(1)
	go func() {
		defer phaseWG.Done()
		localManifest, err := s.buildManifestFreshCoalesced(s.cfg.ProjectRoot, store, includeMedia)
		if err != nil {
			fileErr = err
			return
		}
		synced, conflicts, fileErr = s.pullFilesAgainstManifest(ctx, cli, base, tok, hostID, store, remoteManifest, localManifest)
	}()
	if !opts.SkipDelta {
		phaseWG.Add(1)
		go func() {
			defer phaseWG.Done()
			msgSynced, runSynced, ackSynced, sessSynced, cacheProfilesSynced, deltaErr = s.pullDeltaWithOptions(ctx, cli, base, tok, remoteManifest.HostID, opts.SkipMessages)
		}()
	}
	phaseWG.Wait()
	if fileErr != nil {
		s.recordErr(fileErr)
		return SyncSummary{}, fileErr
	}
	if deltaErr != nil {
		s.recordErr(deltaErr)
		return SyncSummary{}, fmt.Errorf("pull delta: %w", deltaErr)
	}
	summary := SyncSummary{Direction: "pull", PeerURL: sanitizePublicPeerURL(base), PortableBots: len(bundle.Bots), ConfigChanged: changed, FilesChecked: len(remoteManifest.Files), FilesSynced: synced, MessagesSynced: msgSynced, SessionsSynced: sessSynced, RoutineRunsSynced: runSynced, RoutineAcksSynced: ackSynced, CacheWindowProfilesUpdated: cacheProfilesSynced, Conflicts: conflicts, CompletedAt: time.Now().UTC().Format(time.RFC3339)}
	s.recordSync(summary)
	return summary, nil
}

func (s *Syncer) pullFilesAgainstManifest(ctx context.Context, cli *http.Client, base, tok, hostID string, store *state.Store, remoteManifest Manifest, localManifest *Manifest) (int, []string, error) {
	var verifiedDirs map[string]bool
	capHint := len(remoteManifest.Files)
	if capHint > 64 {
		capHint = 64
	}
	toApply := make([]FileEntry, 0, capHint)
	forEachManifestCandidate(remoteManifest.Files, localManifest.Files, func(rf FileEntry, lf FileEntry, ok bool) {
		if !ShouldSyncPath(rf.Path) {
			return
		}
		if rf.UpdatedBy == "" {
			rf.UpdatedBy = remoteManifest.HostID
		}
		if ok {
			if fileEntryUpToDate(lf, rf) {
				return
			}
		} else if rf.Deleted && store == nil {
			return
		}
		if verifiedDirs == nil {
			verifiedDirs = make(map[string]bool, 16)
		}
		if err := checkLocalFileOversized(s.cfg.ProjectRoot, rf.Path, verifiedDirs); errors.Is(err, ErrLocalFileExceedsMaxSyncSize) {
			return
		}
		toApply = append(toApply, rf)
	})
	if len(toApply) == 0 {
		return 0, nil, nil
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
		dlCtx, cancelDL := context.WithCancel(ctx)
		defer cancelDL()
		var dlWG sync.WaitGroup
		for w := 0; w < workers; w++ {
			dlWG.Add(1)
			go func() {
				defer dlWG.Done()
				for idx := range jobCh {
					if dlCtx.Err() != nil {
						fetched[idx].err = dlCtx.Err()
						continue
					}
					data, fErr := fetchPeerFile(dlCtx, cli, base, tok, fetched[idx].entry.Path)
					fetched[idx].data = data
					fetched[idx].err = fErr
					if fErr != nil {
						cancelDL()
					}
				}
			}()
		}
		dlWG.Wait()
	}
	batchItems := make([]RemoteFileApplyItem, 0, len(fetched))
	for _, item := range fetched {
		if item.err != nil {
			return 0, nil, fmt.Errorf("apply %s: %w", item.entry.Path, item.err)
		}
		batchItems = append(batchItems, RemoteFileApplyItem{
			Entry: item.entry,
			Data:  item.data,
		})
	}
	s.fileSyncMu.Lock()
	synced, conflicts, fileErr := ApplyRemoteFileEntriesBatch(s.cfg.ProjectRoot, hostID, store, batchItems)
	s.fileSyncMu.Unlock()
	if fileErr != nil {
		return synced, conflicts, fileErr
	}
	if synced > 0 {
		s.InvalidateManifestCache()
	}
	if synced > 0 || len(conflicts) > 0 {
		paths := make([]string, 0, len(batchItems)+len(conflicts))
		for _, item := range batchItems {
			paths = append(paths, item.Entry.Path)
		}
		paths = append(paths, conflicts...)
		s.notifyFilesSynced(paths)
	}
	return synced, conflicts, nil
}
func forEachManifestCandidate(src, dst []FileEntry, visit func(srcEntry, dstEntry FileEntry, exists bool)) {
	if fileEntriesSortedByPath(src) && fileEntriesSortedByPath(dst) {
		di := 0
		for _, sf := range src {
			for di < len(dst) && dst[di].Path < sf.Path {
				di++
			}
			if di < len(dst) && dst[di].Path == sf.Path {
				visit(sf, dst[di], true)
			} else {
				visit(sf, FileEntry{}, false)
			}
		}
		return
	}
	dstMap := make(map[string]FileEntry, len(dst))
	for _, f := range dst {
		dstMap[f.Path] = f
	}
	for _, sf := range src {
		df, ok := dstMap[sf.Path]
		visit(sf, df, ok)
	}
}

func fileEntriesSortedByPath(files []FileEntry) bool {
	for i := 1; i < len(files); i++ {
		if files[i-1].Path >= files[i].Path {
			return false
		}
	}
	return true
}

func fileEntryUpToDate(dst, src FileEntry) bool {
	if len(src.VC) > 0 && len(dst.VC) > 0 {
		ord := dst.VC.Compare(src.VC)
		return ord == VCEqual || ord == VCAfter
	}
	return !src.Deleted && !dst.Deleted && dst.SHA256 == src.SHA256
}

func (s *Syncer) peerLock(muMap *map[string]*sync.Mutex, peerKey string) *sync.Mutex {
	s.mu.Lock()
	defer s.mu.Unlock()
	if *muMap == nil {
		*muMap = make(map[string]*sync.Mutex)
	}
	m := (*muMap)[peerKey]
	if m == nil {
		m = &sync.Mutex{}
		(*muMap)[peerKey] = m
	}
	return m
}
func (s *Syncer) peerPullLock(peerKey string) *sync.Mutex {
	return s.peerLock(&s.peerPullMu, peerKey)
}
func (s *Syncer) peerPushLock(peerKey string) *sync.Mutex {
	return s.peerLock(&s.peerPushMu, peerKey)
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
	return s.PushToPeerWithOptions(ctx, client, peerBaseURL, peerToken, SyncOptions{})
}
func (s *Syncer) PushToPeerWithOptions(ctx context.Context, client *http.Client, peerBaseURL, peerToken string, opts SyncOptions) (retSummary SyncSummary, retErr error) {
	if s.cfg == nil {
		return SyncSummary{}, errors.New("syncer config is nil")
	}
	base, tok, cli := s.resolvePeer(client, peerBaseURL, peerToken)
	if base == "" {
		return SyncSummary{}, errors.New("peerUrl is required")
	}
	peerKey := sanitizeHostTag(base)
	defer func() {
		s.recordPeerSyncOutcome(peerKey, base, retErr)
	}()
	hostID, store := s.hostAndStore()
	includeMedia := !opts.SkipMedia
	var (
		bundle           config.PortableBundle
		portableHash     string
		skipPortablePush = opts.SkipPortable
	)
	if !opts.SkipPortable {
		bundle = s.exportPortable(hostID)
		portableHash = stablePortablePushKey(bundle)
		skipPortablePush = portableHash != "" && s.hasPushedPortableHash(peerKey, portableHash)
	}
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
	prepCtx, cancelPrep := context.WithCancel(ctx)
	defer cancelPrep()
	var (
		prepWG     sync.WaitGroup
		prepErrMu  sync.Mutex
		prepErrOp  string
		prepErrVal error
	)
	recordPrepErr := func(op string, err error) {
		if err == nil {
			return
		}
		prepErrMu.Lock()
		if prepErrVal == nil {
			prepErrOp = op
			prepErrVal = err
		}
		prepErrMu.Unlock()
		cancelPrep()
	}
	if !skipPortablePush {
		prepWG.Add(1)
		go func() {
			defer prepWG.Done()
			portableErr = s.doPeerJSON(prepCtx, cli, base, http.MethodPost, base+"/api/sync/portable", tok, bundle, &applyResp)
			if portableErr == nil && portableHash != "" {
				s.recordPushedPortableHash(peerKey, portableHash)
			}
			recordPrepErr("push portable config", portableErr)
		}()
	}
	prepWG.Add(2)
	go func() {
		defer prepWG.Done()
		remoteManifest, manifestErr = s.fetchPeerManifest(prepCtx, cli, base, tok, includeMedia)
		recordPrepErr("fetch peer manifest", manifestErr)
	}()
	go func() {
		defer prepWG.Done()
		localManifest, localErr = s.buildManifestFreshCoalesced(s.cfg.ProjectRoot, store, includeMedia)
		recordPrepErr("build local manifest", localErr)
	}()
	prepWG.Wait()
	if prepErrVal != nil {
		if prepErrOp == "fetch peer manifest" && (errors.Is(portableErr, context.Canceled) || errors.Is(localErr, context.Canceled)) {
			s.recordErr(manifestErr)
			return SyncSummary{}, fmt.Errorf("fetch peer manifest: %w", manifestErr)
		}
		if prepErrOp == "build local manifest" && errors.Is(portableErr, context.Canceled) {
			s.recordErr(localErr)
			return SyncSummary{}, localErr
		}
	}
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
	phaseWG.Add(1)
	go func() {
		defer phaseWG.Done()
		synced, conflicts, fileErr = s.pushFilesAgainstManifest(ctx, cli, base, tok, hostID, store, localManifest, remoteManifest)
	}()
	if !opts.SkipDelta {
		phaseWG.Add(1)
		go func() {
			defer phaseWG.Done()
			deltaPeerKey := sanitizeHostTag(remoteManifest.HostID)
			if deltaPeerKey == "" {
				deltaPeerKey = peerKey
			}
			plock := s.peerPushLock(deltaPeerKey)
			plock.Lock()
			msgSynced, runSynced, sessSynced, deltaErr = s.pushDeltaWithOptions(ctx, cli, base, tok, remoteManifest.HostID, opts.SkipMessages)
			plock.Unlock()
		}()
	}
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

func (s *Syncer) pushFilesAgainstManifest(ctx context.Context, cli *http.Client, base, tok, hostID string, store *state.Store, localManifest *Manifest, remoteManifest Manifest) (int, []string, error) {
	now := time.Now()
	capHint := len(localManifest.Files)
	if capHint > 64 {
		capHint = 64
	}
	toPush := make([]FileEntry, 0, capHint)
	checkOversized := s.hasPeerOversizedSkips()
	forEachManifestCandidate(localManifest.Files, remoteManifest.Files, func(lf, rf FileEntry, ok bool) {
		if ok {
			if fileEntryUpToDate(rf, lf) {
				return
			}
		} else if lf.Deleted && store == nil {
			return
		}
		if checkOversized && s.isPeerFileOversizedSkipped(base, lf.Path, lf.SHA256, lf.Deleted, now) {
			return
		}
		toPush = append(toPush, lf)
	})
	if len(toPush) == 0 {
		return 0, nil, nil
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
	allowGzip := s.peerSupportsGzip(base)
	pushCtx, cancelPush := context.WithCancel(ctx)
	defer cancelPush()
	var pushWG sync.WaitGroup
	for w := 0; w < workers; w++ {
		pushWG.Add(1)
		go func() {
			defer pushWG.Done()
			for i := range jobCh {
				if pushCtx.Err() != nil {
					results[i].err = pushCtx.Err()
					continue
				}
				lf := toPush[i]
				var data []byte
				if !lf.Deleted {
					var rErr error
					if data, lf, rErr = readSyncedFileForPush(s.cfg.ProjectRoot, lf); rErr != nil {
						if errors.Is(rErr, ErrSyncFileChangedDuringPush) {
							s.InvalidateManifestCache()
						}
						continue
					}
				}
				conflict, err := pushPeerFileWithGzip(pushCtx, cli, base, tok, hostID, lf, data, allowGzip)
				if err != nil {
					if errors.Is(err, ErrPeerFileSkippedOversized) {
						s.recordPeerFileOversizedSkip(base, lf.Path, lf.SHA256, lf.Deleted, time.Now())
						continue
					}
					results[i].err = fmt.Errorf("push %s: %w", lf.Path, err)
					cancelPush()
					continue
				}
				results[i].pushed = true
				results[i].conflict = conflict
			}
		}()
	}
	pushWG.Wait()
	var (
		synced    int
		conflicts []string
	)
	for _, r := range results {
		if r.err != nil {
			return synced, conflicts, r.err
		}
		if r.pushed {
			synced++
		}
		if r.conflict != "" {
			conflicts = append(conflicts, r.conflict)
		}
	}
	return synced, conflicts, nil
}

// SyncWithPeer performs a directional ("pull", "push") or unified bidirectional
// ("both" / "") sync against a peer. In "both" mode it fetches the remote
// portable bundle and manifest once and builds the local manifest once (reusing
// it across pull and push unless pull actually applied files), avoiding the
// double disk-walk, double manifest fetch, and redundant portable round-trips
// of sequential PullFromPeer + PushToPeer calls.
func (s *Syncer) SyncWithPeer(ctx context.Context, client *http.Client, peerBaseURL, peerToken, direction string) ([]SyncSummary, error) {
	return s.SyncWithPeerWithOptions(ctx, client, peerBaseURL, peerToken, direction, SyncOptions{})
}

func (s *Syncer) SyncWithPeerWithOptions(ctx context.Context, client *http.Client, peerBaseURL, peerToken, direction string, opts SyncOptions) ([]SyncSummary, error) {
	dir := strings.ToLower(strings.TrimSpace(direction))
	switch dir {
	case "pull":
		sum, err := s.PullFromPeerWithOptions(ctx, client, peerBaseURL, peerToken, opts)
		if err != nil {
			return nil, err
		}
		return []SyncSummary{sum}, nil
	case "push":
		sum, err := s.PushToPeerWithOptions(ctx, client, peerBaseURL, peerToken, opts)
		if err != nil {
			return nil, err
		}
		return []SyncSummary{sum}, nil
	case "", "both":
		return s.syncBothWithPeer(ctx, client, peerBaseURL, peerToken, opts)
	default:
		return nil, fmt.Errorf("unsupported sync direction %q", direction)
	}
}

func (s *Syncer) syncBothWithPeer(ctx context.Context, client *http.Client, peerBaseURL, peerToken string, opts SyncOptions) ([]SyncSummary, error) {
	if s.cfg == nil {
		return nil, errors.New("syncer config is nil")
	}
	base, tok, cli := s.resolvePeer(client, peerBaseURL, peerToken)
	if base == "" {
		return nil, errors.New("peerUrl is required")
	}
	peerKey := sanitizeHostTag(base)
	hostID, store := s.hostAndStore()
	includeMedia := !opts.SkipMedia

	// Phase 1: Pull leg (under peerPullLock) with single remote portable fetch,
	// single remote manifest fetch, and single local manifest build in parallel.
	pullLock := s.peerPullLock(peerKey)
	pullLock.Lock()

	var (
		remoteBundle   config.PortableBundle
		portableETag   string
		portableNotMod bool
		portableErr    error
		remoteManifest Manifest
		manifestErr    error
		localManifest  *Manifest
		localErr       error
	)
	prepCtx, cancelPrep := context.WithCancel(ctx)
	defer cancelPrep()
	var (
		prepWG     sync.WaitGroup
		prepErrMu  sync.Mutex
		prepErrOp  string
		prepErrVal error
	)
	recordPrepErr := func(op string, err error) {
		if err == nil {
			return
		}
		prepErrMu.Lock()
		if prepErrVal == nil {
			prepErrOp = op
			prepErrVal = err
		}
		prepErrMu.Unlock()
		cancelPrep()
	}
	if !opts.SkipPortable {
		prepWG.Add(1)
		go func() {
			defer prepWG.Done()
			remoteBundle, portableETag, portableNotMod, portableErr = s.fetchPeerPortableWithETag(prepCtx, cli, base, tok)
			recordPrepErr("fetch peer portable config", portableErr)
		}()
	}
	prepWG.Add(2)
	go func() {
		defer prepWG.Done()
		remoteManifest, manifestErr = s.fetchPeerManifest(prepCtx, cli, base, tok, includeMedia)
		recordPrepErr("fetch peer manifest", manifestErr)
	}()
	go func() {
		defer prepWG.Done()
		localManifest, localErr = s.buildManifestFreshCoalesced(s.cfg.ProjectRoot, store, includeMedia)
		recordPrepErr("build local manifest", localErr)
	}()
	prepWG.Wait()

	if prepErrVal != nil && errors.Is(portableErr, context.Canceled) {
		if prepErrOp == "fetch peer manifest" {
			pullLock.Unlock()
			s.recordErr(manifestErr)
			return nil, fmt.Errorf("fetch peer manifest: %w", manifestErr)
		}
		if prepErrOp == "build local manifest" {
			pullLock.Unlock()
			s.recordErr(localErr)
			return nil, localErr
		}
	}
	if portableErr != nil {
		pullLock.Unlock()
		s.recordErr(portableErr)
		return nil, fmt.Errorf("fetch peer portable config: %w", portableErr)
	}
	var (
		pullConfigChanged bool
		cfgSnap           *config.HubConfig
	)
	if !opts.SkipPortable {
		if !(portableNotMod && s.canSkipApplyRemotePortable(peerKey, portableETag)) {
			var err error
			if pullConfigChanged, _, _, cfgSnap, err = s.applyPortable(remoteBundle); err != nil {
				pullLock.Unlock()
				s.recordErr(err)
				return nil, fmt.Errorf("apply portable config: %w", err)
			}
			s.recordAppliedRemotePortableETag(peerKey, portableETag)
		}
	}
	if cfgSnap == nil {
		cfgSnap = s.cfg
	}
	s.mu.Lock()
	needGlue := pullConfigChanged || !s.glueSyncedOnce
	s.mu.Unlock()
	if needGlue {
		if err := RebuildWorkspaceGlue(cfgSnap); err != nil {
			pullLock.Unlock()
			s.recordErr(err)
			return nil, err
		}
		s.mu.Lock()
		s.glueSyncedOnce = true
		s.mu.Unlock()
	}
	if manifestErr != nil {
		pullLock.Unlock()
		s.recordErr(manifestErr)
		return nil, fmt.Errorf("fetch peer manifest: %w", manifestErr)
	}
	if localErr != nil {
		pullLock.Unlock()
		s.recordErr(localErr)
		return nil, localErr
	}

	var (
		pullSynced     int
		pullConflicts  []string
		pullFileErr    error
		pullMsgSynced       int
		pullRunSynced       int
		pullAckSynced       int
		pullSessSynced      int
		pullCacheProfiles   int
		pullDeltaErr        error
	)
	var pullWG sync.WaitGroup
	pullWG.Add(1)
	go func() {
		defer pullWG.Done()
		pullSynced, pullConflicts, pullFileErr = s.pullFilesAgainstManifest(ctx, cli, base, tok, hostID, store, remoteManifest, localManifest)
	}()
	if !opts.SkipDelta {
		pullWG.Add(1)
		go func() {
			defer pullWG.Done()
			pullMsgSynced, pullRunSynced, pullAckSynced, pullSessSynced, pullCacheProfiles, pullDeltaErr = s.pullDeltaWithOptions(ctx, cli, base, tok, remoteManifest.HostID, opts.SkipMessages)
		}()
	}
	pullWG.Wait()
	pullLock.Unlock()

	if pullFileErr != nil {
		s.recordErr(pullFileErr)
		return nil, pullFileErr
	}
	if pullDeltaErr != nil {
		s.recordErr(pullDeltaErr)
		return nil, fmt.Errorf("pull delta: %w", pullDeltaErr)
	}

	pullSummary := SyncSummary{
		Direction:                  "pull",
		PeerURL:                    sanitizePublicPeerURL(base),
		PortableBots:               len(remoteBundle.Bots),
		ConfigChanged:              pullConfigChanged,
		FilesChecked:               len(remoteManifest.Files),
		FilesSynced:                pullSynced,
		MessagesSynced:             pullMsgSynced,
		SessionsSynced:             pullSessSynced,
		RoutineRunsSynced:          pullRunSynced,
		RoutineAcksSynced:          pullAckSynced,
		CacheWindowProfilesUpdated: pullCacheProfiles,
		Conflicts:                  pullConflicts,
		CompletedAt:                time.Now().UTC().Format(time.RFC3339),
	}

	// If pull applied files or RebuildWorkspaceGlue wrote workspace files,
	// rebuild localManifest once so push sees the updated local state and
	// vector clocks. Otherwise reuse localManifest directly.
	if pullSynced > 0 || needGlue {
		if needGlue && pullSynced == 0 {
			s.InvalidateManifestCache()
		}
		var rebuildErr error
		localManifest, rebuildErr = s.buildManifestFreshCoalesced(s.cfg.ProjectRoot, store, includeMedia)
		if rebuildErr != nil {
			s.recordErr(rebuildErr)
			return []SyncSummary{pullSummary}, rebuildErr
		}
	}

	// Phase 2: Push leg reusing remoteManifest and localManifest, skipping
	// POST /api/sync/portable when local ContentHash is unchanged.
	var (
		localBundle      config.PortableBundle
		portableHash     string
		skipPortablePush = opts.SkipPortable
	)
	if !opts.SkipPortable {
		localBundle = s.exportPortable(hostID)
		portableHash = stablePortablePushKey(localBundle)
		skipPortablePush = portableHash != "" && s.hasPushedPortableHash(peerKey, portableHash)
	}

	var (
		applyResp struct {
			Changed bool `json:"changed"`
		}
		pushPortableErr error
		pushSynced      int
		pushConflicts   []string
		pushFileErr     error
		pushMsgSynced   int
		pushRunSynced   int
		pushSessSynced  int
		pushDeltaErr    error
	)
	pushCtx, cancelPush := context.WithCancel(ctx)
	defer cancelPush()
	var (
		pushWG     sync.WaitGroup
		pushErrMu  sync.Mutex
		pushErrOp  string
		pushErrVal error
	)
	recordPushErr := func(op string, err error) {
		if err == nil {
			return
		}
		pushErrMu.Lock()
		if pushErrVal == nil {
			pushErrOp = op
			pushErrVal = err
		}
		pushErrMu.Unlock()
		cancelPush()
	}
	if !skipPortablePush {
		pushWG.Add(1)
		go func() {
			defer pushWG.Done()
			pushPortableErr = s.doPeerJSON(pushCtx, cli, base, http.MethodPost, base+"/api/sync/portable", tok, localBundle, &applyResp)
			if pushPortableErr == nil && portableHash != "" {
				s.recordPushedPortableHash(peerKey, portableHash)
			}
			recordPushErr("push portable config", pushPortableErr)
		}()
	}
	pushWG.Add(1)
	go func() {
		defer pushWG.Done()
		pushSynced, pushConflicts, pushFileErr = s.pushFilesAgainstManifest(pushCtx, cli, base, tok, hostID, store, localManifest, remoteManifest)
		recordPushErr("push files", pushFileErr)
	}()
	if !opts.SkipDelta {
		pushWG.Add(1)
		go func() {
			defer pushWG.Done()
			deltaPeerKey := sanitizeHostTag(remoteManifest.HostID)
			if deltaPeerKey == "" {
				deltaPeerKey = peerKey
			}
			plock := s.peerPushLock(deltaPeerKey)
			plock.Lock()
			pushMsgSynced, pushRunSynced, pushSessSynced, pushDeltaErr = s.pushDeltaWithOptions(pushCtx, cli, base, tok, remoteManifest.HostID, opts.SkipMessages)
			plock.Unlock()
			recordPushErr("push delta", pushDeltaErr)
		}()
	}
	pushWG.Wait()

	if pushErrVal != nil {
		if pushErrOp == "push files" && errors.Is(pushPortableErr, context.Canceled) {
			s.recordErr(pushFileErr)
			return []SyncSummary{pullSummary}, pushFileErr
		}
		if pushErrOp == "push delta" && (errors.Is(pushPortableErr, context.Canceled) || errors.Is(pushFileErr, context.Canceled)) {
			s.recordErr(pushDeltaErr)
			return []SyncSummary{pullSummary}, fmt.Errorf("push delta: %w", pushDeltaErr)
		}
	}
	if pushPortableErr != nil {
		s.recordErr(pushPortableErr)
		return []SyncSummary{pullSummary}, fmt.Errorf("push portable config: %w", pushPortableErr)
	}
	if pushFileErr != nil {
		s.recordErr(pushFileErr)
		return []SyncSummary{pullSummary}, pushFileErr
	}
	if pushDeltaErr != nil {
		s.recordErr(pushDeltaErr)
		return []SyncSummary{pullSummary}, fmt.Errorf("push delta: %w", pushDeltaErr)
	}

	pushSummary := SyncSummary{
		Direction:         "push",
		PeerURL:           sanitizePublicPeerURL(base),
		PortableBots:      len(localBundle.Bots),
		ConfigChanged:     applyResp.Changed,
		FilesChecked:      len(localManifest.Files),
		FilesSynced:       pushSynced,
		MessagesSynced:    pushMsgSynced,
		SessionsSynced:    pushSessSynced,
		RoutineRunsSynced: pushRunSynced,
		Conflicts:         pushConflicts,
		CompletedAt:       time.Now().UTC().Format(time.RFC3339),
	}
	s.recordSync(pushSummary)
	return []SyncSummary{pullSummary, pushSummary}, nil
}
func (s *Syncer) pullDelta(ctx context.Context, cli *http.Client, base, tok, peerHost string) (int, int, int, int, error) {
	msgs, runs, acks, sess, _, err := s.pullDeltaWithOptions(ctx, cli, base, tok, peerHost, false)
	return msgs, runs, acks, sess, err
}
func (s *Syncer) pullDeltaWithOptions(ctx context.Context, cli *http.Client, base, tok, peerHost string, skipMessages bool) (int, int, int, int, int, error) {
	hostID, store := s.hostAndStore()
	if store == nil {
		return 0, 0, 0, 0, 0, nil
	}
	peerKey := sanitizeHostTag(peerHost)
	if peerKey == "" {
		peerKey = sanitizeHostTag(base)
	}
	msgKey := "sync_cursor:pull_msg:" + peerKey
	runKey := "sync_cursor:pull_run:" + peerKey
	ackKey := "sync_cursor:pull_ack:" + peerKey
	sessKey := "sync_cursor:pull_session:" + peerKey
	telemetryKey := "sync_cursor:pull_telemetry:" + peerKey
	readStateKey := "sync_cursor:pull_read_state:" + peerKey
	predKey := "sync_cursor:pull_pred:" + peerKey
	pinnedKey := "sync_cursor:pull_pinned_artifact:" + peerKey
	compBlockKey := "sync_cursor:pull_compaction_block:" + peerKey
	watchStateKey := "sync_cursor:pull_watch_state:" + peerKey
	conflictResKey := "sync_cursor:pull_conflict_res:" + peerKey
	var afterMsgID int64
	if !skipMessages {
		if raw := store.GetMeta(msgKey); raw != "" {
			if n, err := strconv.ParseInt(raw, 10, 64); err == nil && n > 0 {
				afterMsgID = n
			}
		}
	}
	afterRunAt := store.GetMeta(runKey)
	afterAckAt := store.GetMeta(ackKey)
	afterSessionAt := store.GetMeta(sessKey)
	afterTelemetryAt := store.GetMeta(telemetryKey)
	afterReadStateAt := store.GetMeta(readStateKey)
	afterPredAt := store.GetMeta(predKey)
	afterPinnedAt := store.GetMeta(pinnedKey)
	afterCompBlockAt := store.GetMeta(compBlockKey)
	afterWatchStateAt := store.GetMeta(watchStateKey)
	afterConflictResAt := store.GetMeta(conflictResKey)
	totalMsgs, totalRuns, totalAcks, totalSessions, totalCacheProfiles := 0, 0, 0, 0, 0
	var appliedConflictRes []state.SyncConflict
	changedReadBotsSet := make(map[string]struct{})
	var changedReadBots []string
	recordChangedReadBots := func(ids []string) {
		for _, id := range ids {
			id = strings.TrimSpace(id)
			if id == "" {
				continue
			}
			if _, ok := changedReadBotsSet[id]; !ok {
				changedReadBotsSet[id] = struct{}{}
				changedReadBots = append(changedReadBots, id)
			}
		}
	}
	changedPinnedBotsSet := make(map[string]struct{})
	var changedPinnedBots []string
	recordChangedPinnedBots := func(ids []string) {
		for _, id := range ids {
			id = strings.TrimSpace(id)
			if id == "" {
				continue
			}
			if _, ok := changedPinnedBotsSet[id]; !ok {
				changedPinnedBotsSet[id] = struct{}{}
				changedPinnedBots = append(changedPinnedBots, id)
			}
		}
	}
	batchLimit := 1000
	for round := 0; round < 200; round++ {
		q := url.Values{}
		if skipMessages {
			q.Set("skipMessages", "1")
		} else {
			q.Set("afterMsgId", strconv.FormatInt(afterMsgID, 10))
		}
		q.Set("limit", strconv.Itoa(batchLimit))
		if afterRunAt != "" {
			q.Set("afterRunAt", afterRunAt)
		}
		if afterAckAt != "" {
			q.Set("afterAckAt", afterAckAt)
		}
		q.Set("afterSessionAt", afterSessionAt)
		q.Set("afterTelemetryAt", afterTelemetryAt)
		q.Set("afterReadStateAt", afterReadStateAt)
		q.Set("afterPredAt", afterPredAt)
		q.Set("afterPinnedArtifactAt", afterPinnedAt)
		q.Set("afterCompactionBlockAt", afterCompBlockAt)
		q.Set("afterWatchStateAt", afterWatchStateAt)
		q.Set("afterConflictResAt", afterConflictResAt)
		if strings.TrimSpace(hostID) != "" {
			q.Set("excludeOrigin", hostID)
		}
		var delta state.SyncDelta
		if err := s.doPeerJSON(ctx, cli, base, http.MethodGet, base+"/api/sync/delta?"+q.Encode(), tok, nil, &delta); err != nil {
			if errors.Is(err, errJSONResponseTooLarge) && batchLimit > 1 {
				batchLimit = max(1, batchLimit/2)
				continue
			}
			if totalCacheProfiles > 0 {
				s.notifyCacheWindowProfilesUpdated()
			}
			s.notifyBotReadStatesUpdated(changedReadBots)
			s.notifyPinnedArtifactsUpdated(changedPinnedBots)
			s.notifyConflictResolutionsSynced(appliedConflictRes)
			return totalMsgs, totalRuns, totalAcks, totalSessions, totalCacheProfiles, err
		}
		importDelta := delta
		if skipMessages {
			importDelta.Messages = nil
		}
		impRes, err := store.ImportSyncDelta(importDelta)
		if err != nil {
			if totalCacheProfiles > 0 {
				s.notifyCacheWindowProfilesUpdated()
			}
			s.notifyBotReadStatesUpdated(changedReadBots)
			s.notifyPinnedArtifactsUpdated(changedPinnedBots)
			s.notifyConflictResolutionsSynced(appliedConflictRes)
			return totalMsgs, totalRuns, totalAcks, totalSessions, totalCacheProfiles, err
		}
		if len(impRes.AppliedConflictResolutions) > 0 {
			projectRoot := ""
			if s.cfg != nil {
				projectRoot = s.cfg.ProjectRoot
			}
			if CleanupResolvedConflictCopies(projectRoot, store, impRes.AppliedConflictResolutions) > 0 {
				s.InvalidateManifestCache()
			}
			appliedConflictRes = append(appliedConflictRes, impRes.AppliedConflictResolutions...)
		}
		if len(impRes.AppliedComposerPredictions) > 0 {
			s.mu.Lock()
			predCb := s.onComposerPredictionsSync
			s.mu.Unlock()
			if predCb != nil {
				predCb(impRes.AppliedComposerPredictions)
			}
		}
		totalSessions += impRes.SessionsSynced
		totalMsgs += impRes.Messages.Affected
		totalRuns += impRes.RoutineRunsInserted
		totalAcks += impRes.RoutineAcksSynced + impRes.RoutineWatchStatesSynced
		totalCacheProfiles += impRes.CacheWindowProfilesUpdated
		recordChangedReadBots(impRes.BotReadStatesChangedBots)
		recordChangedPinnedBots(impRes.PinnedArtifactsChangedBots)
		if impRes.Messages.Affected > 0 {
			recordChangedReadBots(impRes.Messages.TouchedBots)
		}
		metaUpdates := make(map[string]string, 7)
		if delta.NextSessionCursor != "" && state.CompareSessionSyncCursor(delta.NextSessionCursor, afterSessionAt) > 0 {
			afterSessionAt = delta.NextSessionCursor
			metaUpdates[sessKey] = afterSessionAt
		}
		if !skipMessages && delta.NextMsgCursor > afterMsgID {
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
		if delta.NextTelemetryCursor != "" && state.CompareTurnTelemetryCursor(delta.NextTelemetryCursor, afterTelemetryAt) > 0 {
			afterTelemetryAt = delta.NextTelemetryCursor
			metaUpdates[telemetryKey] = afterTelemetryAt
		}
		if delta.NextReadStateCursor != "" && state.CompareBotReadStateCursor(delta.NextReadStateCursor, afterReadStateAt) > 0 {
			afterReadStateAt = delta.NextReadStateCursor
			metaUpdates[readStateKey] = afterReadStateAt
		}
		if delta.NextComposerPredCursor != "" && state.CompareComposerPredictionCursor(delta.NextComposerPredCursor, afterPredAt) > 0 {
			afterPredAt = delta.NextComposerPredCursor
			metaUpdates[predKey] = afterPredAt
		}
		if delta.NextPinnedArtifactCursor != "" && state.ComparePinnedArtifactCursor(delta.NextPinnedArtifactCursor, afterPinnedAt) > 0 {
			afterPinnedAt = delta.NextPinnedArtifactCursor
			metaUpdates[pinnedKey] = afterPinnedAt
		}
		if delta.NextCompactionBlockCursor != "" && state.CompareCompactionBlockCursor(delta.NextCompactionBlockCursor, afterCompBlockAt) > 0 {
			afterCompBlockAt = delta.NextCompactionBlockCursor
			metaUpdates[compBlockKey] = afterCompBlockAt
		}
		if delta.NextWatchStateCursor != "" && delta.NextWatchStateCursor > afterWatchStateAt {
			afterWatchStateAt = delta.NextWatchStateCursor
			metaUpdates[watchStateKey] = afterWatchStateAt
		}
		if delta.NextConflictResCursor != "" && state.CompareSyncConflictResolutionCursor(delta.NextConflictResCursor, afterConflictResAt) > 0 {
			afterConflictResAt = delta.NextConflictResCursor
			metaUpdates[conflictResKey] = afterConflictResAt
		}
		if len(metaUpdates) > 0 {
			_ = store.SetMetaBatch(metaUpdates)
		}
		msgCount := len(delta.Messages)
		if skipMessages {
			msgCount = 0
		}
		if msgCount == 0 && len(delta.RoutineRuns) == 0 && len(delta.RoutineErrorAcks) == 0 && len(delta.RoutineWatchStates) == 0 && len(delta.Sessions) == 0 && len(delta.TurnTelemetry) == 0 && len(delta.BotReadStates) == 0 && len(delta.ComposerPredictions) == 0 && len(delta.PinnedArtifacts) == 0 && len(delta.CompactionBlocks) == 0 && len(delta.ConflictResolutions) == 0 {
			break
		}
		if msgCount < batchLimit && len(delta.RoutineRuns) < batchLimit && len(delta.RoutineErrorAcks) < batchLimit && len(delta.RoutineWatchStates) < batchLimit && len(delta.Sessions) < batchLimit && len(delta.TurnTelemetry) < batchLimit && len(delta.BotReadStates) < batchLimit && len(delta.ComposerPredictions) < batchLimit && len(delta.PinnedArtifacts) < batchLimit && len(delta.CompactionBlocks) < batchLimit && len(delta.ConflictResolutions) < batchLimit {
			break
		}
	}
	if totalCacheProfiles > 0 {
		s.notifyCacheWindowProfilesUpdated()
	}
	if totalMsgs > 0 {
		s.notifyMessagesSynced(totalMsgs)
	}
	s.notifyBotReadStatesUpdated(changedReadBots)
	s.notifyPinnedArtifactsUpdated(changedPinnedBots)
	s.notifyConflictResolutionsSynced(appliedConflictRes)
	return totalMsgs, totalRuns, totalAcks, totalSessions, totalCacheProfiles, nil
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
	return s.pushDeltaWithOptions(ctx, cli, base, tok, peerHost, false)
}
func (s *Syncer) pushDeltaWithOptions(ctx context.Context, cli *http.Client, base, tok, peerHost string, skipMessages bool) (int, int, int, error) {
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
	telemetryKey := "sync_cursor:push_telemetry:" + peerKey
	readStateKey := "sync_cursor:push_read_state:" + peerKey
	predKey := "sync_cursor:push_pred:" + peerKey
	pinnedKey := "sync_cursor:push_pinned_artifact:" + peerKey
	compBlockKey := "sync_cursor:push_compaction_block:" + peerKey
	watchStateKey := "sync_cursor:push_watch_state:" + peerKey
	conflictResKey := "sync_cursor:push_conflict_res:" + peerKey
	var afterMsgID int64
	if !skipMessages {
		if raw := store.GetMeta(msgKey); raw != "" {
			if n, err := strconv.ParseInt(raw, 10, 64); err == nil && n > 0 {
				afterMsgID = n
			}
		}
	}
	afterRunAt := store.GetMeta(runKey)
	afterAckAt := store.GetMeta(ackKey)
	afterSessionAt := store.GetMeta(sessKey)
	afterTelemetryAt := store.GetMeta(telemetryKey)
	afterReadStateAt := store.GetMeta(readStateKey)
	afterPredAt := store.GetMeta(predKey)
	afterPinnedAt := store.GetMeta(pinnedKey)
	afterCompBlockAt := store.GetMeta(compBlockKey)
	afterWatchStateAt := store.GetMeta(watchStateKey)
	afterConflictResAt := store.GetMeta(conflictResKey)
	totalMsgs, totalRuns, totalSessions := 0, 0, 0
	const pushBatchLimit = 1000
	for round := 0; round < 50; round++ {
		var (
			msgs    []state.SyncMessageRow
			nextMsg int64
			err     error
		)
		if !skipMessages {
			msgs, nextMsg, err = store.ExportMessagesSinceExcludingOrigin(afterMsgID, pushBatchLimit, peerHost)
			if err != nil {
				return totalMsgs, totalRuns, totalSessions, err
			}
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
		telemetryRows, nextTelemetry, err := store.ExportTurnTelemetrySinceExcludingOrigin(afterTelemetryAt, pushBatchLimit, peerHost)
		if err != nil {
			return totalMsgs, totalRuns, totalSessions, err
		}
		readStateRows, nextReadState, err := store.ExportBotReadStatesSinceExcludingOrigin(afterReadStateAt, pushBatchLimit, peerHost)
		if err != nil {
			return totalMsgs, totalRuns, totalSessions, err
		}
		predRows, nextPred, err := store.ExportComposerPredictionsSinceExcludingOrigin(afterPredAt, pushBatchLimit, peerHost)
		if err != nil {
			return totalMsgs, totalRuns, totalSessions, err
		}
		pinnedRows, nextPinned, err := store.ExportPinnedArtifactsSinceExcludingOrigin(afterPinnedAt, pushBatchLimit, peerHost)
		if err != nil {
			return totalMsgs, totalRuns, totalSessions, err
		}
		compRows, nextComp, err := store.ExportCompactionBlocksSince(afterCompBlockAt, pushBatchLimit)
		if err != nil {
			return totalMsgs, totalRuns, totalSessions, err
		}
		watchStateRows, nextWatchState, err := store.ExportRoutineWatchStatesSince(afterWatchStateAt, pushBatchLimit)
		if err != nil {
			return totalMsgs, totalRuns, totalSessions, err
		}
		conflictResRows, nextConflictRes, err := store.ExportSyncConflictResolutionsSinceExcludingOrigin(afterConflictResAt, pushBatchLimit, peerHost)
		if err != nil {
			return totalMsgs, totalRuns, totalSessions, err
		}
		sessions := mergeReferencedSessions(store, exportedSessions, msgs)
		if len(msgs) == 0 && len(runs) == 0 && len(acks) == 0 && len(watchStateRows) == 0 && len(sessions) == 0 && len(telemetryRows) == 0 && len(readStateRows) == 0 && len(predRows) == 0 && len(pinnedRows) == 0 && len(compRows) == 0 && len(conflictResRows) == 0 {
			emptyMeta := make(map[string]string, 7)
			if !skipMessages && nextMsg > afterMsgID {
				afterMsgID = nextMsg
				emptyMeta[msgKey] = strconv.FormatInt(afterMsgID, 10)
			}
			if nextTelemetry != "" && state.CompareTurnTelemetryCursor(nextTelemetry, afterTelemetryAt) > 0 {
				afterTelemetryAt = nextTelemetry
				emptyMeta[telemetryKey] = afterTelemetryAt
			}
			if nextReadState != "" && state.CompareBotReadStateCursor(nextReadState, afterReadStateAt) > 0 {
				afterReadStateAt = nextReadState
				emptyMeta[readStateKey] = afterReadStateAt
			}
			if nextPred != "" && state.CompareComposerPredictionCursor(nextPred, afterPredAt) > 0 {
				afterPredAt = nextPred
				emptyMeta[predKey] = afterPredAt
			}
			if nextPinned != "" && state.ComparePinnedArtifactCursor(nextPinned, afterPinnedAt) > 0 {
				afterPinnedAt = nextPinned
				emptyMeta[pinnedKey] = afterPinnedAt
			}
			if nextComp != "" && state.CompareCompactionBlockCursor(nextComp, afterCompBlockAt) > 0 {
				afterCompBlockAt = nextComp
				emptyMeta[compBlockKey] = afterCompBlockAt
			}
			if nextConflictRes != "" && state.CompareSyncConflictResolutionCursor(nextConflictRes, afterConflictResAt) > 0 {
				afterConflictResAt = nextConflictRes
				emptyMeta[conflictResKey] = afterConflictResAt
			}
			if len(emptyMeta) > 0 {
				_ = store.SetMetaBatch(emptyMeta)
			}
			break
		}
		delta := state.SyncDelta{
			Messages:                  msgs,
			NextMsgCursor:             nextMsg,
			RoutineRuns:               runs,
			NextRunCursor:             nextRun,
			RoutineErrorAcks:          acks,
			NextAckCursor:             nextAck,
			RoutineWatchStates:        watchStateRows,
			NextWatchStateCursor:      nextWatchState,
			Sessions:                  sessions,
			NextSessionCursor:         nextSess,
			TurnTelemetry:             telemetryRows,
			NextTelemetryCursor:       nextTelemetry,
			BotReadStates:             readStateRows,
			NextReadStateCursor:       nextReadState,
			ComposerPredictions:       predRows,
			NextComposerPredCursor:    nextPred,
			PinnedArtifacts:           pinnedRows,
			NextPinnedArtifactCursor:  nextPinned,
			CompactionBlocks:          compRows,
			NextCompactionBlockCursor: nextComp,
			ConflictResolutions:       conflictResRows,
			NextConflictResCursor:     nextConflictRes,
		}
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
		metaUpdates := make(map[string]string, 7)
		if !skipMessages && nextMsg > afterMsgID {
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
		if nextTelemetry != "" && state.CompareTurnTelemetryCursor(nextTelemetry, afterTelemetryAt) > 0 {
			afterTelemetryAt = nextTelemetry
			metaUpdates[telemetryKey] = afterTelemetryAt
		}
		if nextReadState != "" && state.CompareBotReadStateCursor(nextReadState, afterReadStateAt) > 0 {
			afterReadStateAt = nextReadState
			metaUpdates[readStateKey] = afterReadStateAt
		}
		if nextPred != "" && state.CompareComposerPredictionCursor(nextPred, afterPredAt) > 0 {
			afterPredAt = nextPred
			metaUpdates[predKey] = afterPredAt
		}
		if nextPinned != "" && state.ComparePinnedArtifactCursor(nextPinned, afterPinnedAt) > 0 {
			afterPinnedAt = nextPinned
			metaUpdates[pinnedKey] = afterPinnedAt
		}
		if nextComp != "" && state.CompareCompactionBlockCursor(nextComp, afterCompBlockAt) > 0 {
			afterCompBlockAt = nextComp
			metaUpdates[compBlockKey] = afterCompBlockAt
		}
		if nextWatchState != "" && nextWatchState > afterWatchStateAt {
			afterWatchStateAt = nextWatchState
			metaUpdates[watchStateKey] = afterWatchStateAt
		}
		if nextConflictRes != "" && state.CompareSyncConflictResolutionCursor(nextConflictRes, afterConflictResAt) > 0 {
			afterConflictResAt = nextConflictRes
			metaUpdates[conflictResKey] = afterConflictResAt
		}
		if len(metaUpdates) > 0 {
			_ = store.SetMetaBatch(metaUpdates)
		}
		if len(msgs) < pushBatchLimit && len(runs) < pushBatchLimit && len(acks) < pushBatchLimit && len(watchStateRows) < pushBatchLimit && len(exportedSessions) < pushBatchLimit && len(telemetryRows) < pushBatchLimit && len(readStateRows) < pushBatchLimit && len(predRows) < pushBatchLimit && len(pinnedRows) < pushBatchLimit && len(compRows) < pushBatchLimit && len(conflictResRows) < pushBatchLimit {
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
		cli = defaultSyncHTTPClient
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

var (
	errJSONResponseTooLarge = errors.New("json response exceeds max size")
	defaultSyncHTTPClient   = newDefaultSyncHTTPClient()
	syncerBodyBufPool       = sync.Pool{
		New: func() any { return bytes.NewBuffer(make([]byte, 0, 4096)) },
	}
)

func newDefaultSyncHTTPClient() *http.Client {
	if base, ok := http.DefaultTransport.(*http.Transport); ok {
		tr := base.Clone()
		tr.MaxIdleConns = 64
		tr.MaxIdleConnsPerHost = 16
		tr.IdleConnTimeout = 90 * time.Second
		return &http.Client{Transport: tr, Timeout: 30 * time.Second}
	}
	return &http.Client{Timeout: 30 * time.Second}
}

const (
	syncerBodyBufMaxCap = 256 << 10
)

func putSyncerBodyBuf(pb *bytes.Buffer) {
	if pb != nil && pb.Cap() <= syncerBodyBufMaxCap {
		pb.Reset()
		syncerBodyBufPool.Put(pb)
	}
}

func readBoundedBody(r io.Reader, contentLength, maxBytes int64) ([]byte, bool, error) {
	data, pb, tooLarge, err := readBoundedBodyWithPool(r, contentLength, maxBytes, false)
	if pb != nil {
		var out []byte
		if !tooLarge {
			out = make([]byte, len(data))
			copy(out, data)
		}
		putSyncerBodyBuf(pb)
		return out, tooLarge, err
	}
	return data, tooLarge, err
}

// readBoundedBodyPooled reads r up to maxBytes, returning a borrowed pooled
// buffer (pb) when available so callers that immediately unmarshal JSON can
// avoid a full-body allocation and copy. Callers must invoke putSyncerBodyBuf(pb)
// once they are done reading data.
func readBoundedBodyPooled(r io.Reader, contentLength, maxBytes int64) ([]byte, *bytes.Buffer, bool, error) {
	return readBoundedBodyWithPool(r, contentLength, maxBytes, true)
}

func readBoundedBodyWithPool(r io.Reader, contentLength, maxBytes int64, poolFixed bool) ([]byte, *bytes.Buffer, bool, error) {
	if contentLength > maxBytes {
		return nil, nil, true, nil
	}
	if contentLength == 0 {
		var extra [1]byte
		en, rerr := r.Read(extra[:])
		if en == 0 {
			if rerr == nil || errors.Is(rerr, io.EOF) {
				return []byte{}, nil, false, nil
			}
			return nil, nil, false, rerr
		}
		if maxBytes <= 0 {
			return nil, nil, true, nil
		}
		pb := syncerBodyBufPool.Get().(*bytes.Buffer)
		pb.Reset()
		pb.Write(extra[:en])
		var readErr error
		if rerr != nil {
			if !errors.Is(rerr, io.EOF) {
				readErr = rerr
			}
		} else {
			_, readErr = pb.ReadFrom(io.LimitReader(r, maxBytes+1-int64(en)))
		}
		tooLarge := int64(pb.Len()) > maxBytes
		if tooLarge {
			return nil, pb, true, readErr
		}
		return pb.Bytes(), pb, false, readErr
	}
	if contentLength > 0 {
		if poolFixed && contentLength <= syncerBodyBufMaxCap {
			pb := syncerBodyBufPool.Get().(*bytes.Buffer)
			pb.Reset()
			pb.Grow(int(contentLength) + 1)
			buf := pb.AvailableBuffer()[:contentLength]
			n, err := io.ReadFull(r, buf)
			pb.Write(buf[:n])
			if err != nil {
				return pb.Bytes(), pb, false, err
			}
			extra := pb.AvailableBuffer()[:1]
			en, perr := r.Read(extra)
			if en == 0 {
				if perr == nil || errors.Is(perr, io.EOF) {
					return pb.Bytes(), pb, false, nil
				}
				return pb.Bytes(), pb, false, perr
			}
			if contentLength == maxBytes {
				return nil, pb, true, nil
			}
			pb.Write(extra[:en])
			if perr != nil {
				if errors.Is(perr, io.EOF) {
					return pb.Bytes(), pb, false, nil
				}
				return pb.Bytes(), pb, false, perr
			}
			_, readErr := pb.ReadFrom(io.LimitReader(r, maxBytes+1-contentLength-int64(en)))
			tooLarge := int64(pb.Len()) > maxBytes
			if tooLarge {
				return nil, pb, true, readErr
			}
			return pb.Bytes(), pb, false, readErr
		}
		buf := make([]byte, contentLength)
		n, err := io.ReadFull(r, buf)
		if err != nil {
			return buf[:n], nil, false, err
		}
		var extra [1]byte
		en, perr := r.Read(extra[:])
		if en == 0 {
			if perr == nil || errors.Is(perr, io.EOF) {
				return buf, nil, false, nil
			}
			return buf, nil, false, perr
		}
		if contentLength == maxBytes {
			return nil, nil, true, nil
		}
		if perr != nil {
			if errors.Is(perr, io.EOF) {
				return append(buf, extra[:en]...), nil, false, nil
			}
			return append(buf, extra[:en]...), nil, false, perr
		}
		pb := syncerBodyBufPool.Get().(*bytes.Buffer)
		pb.Reset()
		pb.Write(buf)
		pb.Write(extra[:en])
		_, readErr := pb.ReadFrom(io.LimitReader(r, maxBytes+1-contentLength-int64(en)))
		tooLarge := int64(pb.Len()) > maxBytes
		if tooLarge {
			return nil, pb, true, readErr
		}
		return pb.Bytes(), pb, false, readErr
	}
	pb := syncerBodyBufPool.Get().(*bytes.Buffer)
	pb.Reset()
	_, err := pb.ReadFrom(io.LimitReader(r, maxBytes+1))
	tooLarge := int64(pb.Len()) > maxBytes
	if tooLarge {
		return nil, pb, true, err
	}
	return pb.Bytes(), pb, false, err
}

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

func (s *Syncer) hasPeerOversizedSkips() bool {
	if s == nil {
		return false
	}
	s.oversizedMu.RLock()
	has := len(s.peerOversizedSkip) > 0
	s.oversizedMu.RUnlock()
	return has
}

func (s *Syncer) isPeerFileOversizedSkipped(base, relPath, sha256 string, deleted bool, now time.Time) bool {
	if s == nil || base == "" || relPath == "" {
		return false
	}
	key := peerOversizedSkipKey{peerBase: base, relPath: relPath}
	s.oversizedMu.RLock()
	if s.peerOversizedSkip == nil {
		s.oversizedMu.RUnlock()
		return false
	}
	entry, ok := s.peerOversizedSkip[key]
	s.oversizedMu.RUnlock()
	if !ok {
		return false
	}
	if !now.Before(entry.expiresAt) || entry.deleted != deleted || entry.sha256 != sha256 {
		s.oversizedMu.Lock()
		if cur, stillOK := s.peerOversizedSkip[key]; stillOK && (!now.Before(cur.expiresAt) || cur.deleted != deleted || cur.sha256 != sha256) {
			delete(s.peerOversizedSkip, key)
		}
		s.oversizedMu.Unlock()
		return false
	}
	return true
}

func (s *Syncer) recordPeerFileOversizedSkip(base, relPath, sha256 string, deleted bool, now time.Time) {
	if s == nil || base == "" || relPath == "" {
		return
	}
	key := peerOversizedSkipKey{peerBase: base, relPath: relPath}
	s.oversizedMu.Lock()
	defer s.oversizedMu.Unlock()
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
	gz, buf, ok := maybeGzipBytesPooled(raw)
	if !ok {
		return raw, false
	}
	out := make([]byte, len(gz))
	copy(out, gz)
	putSyncerBodyBuf(buf)
	return out, true
}

// maybeGzipBytesPooled compresses raw into a pooled bytes.Buffer without copying.
// When ok is true, callers must invoke putSyncerBodyBuf(pooled) once finished
// reading the returned slice.
func maybeGzipBytesPooled(raw []byte) ([]byte, *bytes.Buffer, bool) {
	if len(raw) < syncerGzipMinBodyBytes {
		return raw, nil, false
	}
	buf := syncerBodyBufPool.Get().(*bytes.Buffer)
	buf.Reset()
	gz, _ := syncerGzipWriterPool.Get().(*gzip.Writer)
	if gz == nil {
		var err error
		gz, err = gzip.NewWriterLevel(buf, gzip.BestSpeed)
		if err != nil {
			putSyncerBodyBuf(buf)
			return raw, nil, false
		}
	} else {
		gz.Reset(buf)
	}
	_, wErr := gz.Write(raw)
	cErr := gz.Close()
	syncerGzipWriterPool.Put(gz)
	if wErr == nil && cErr == nil && buf.Len() > 0 && buf.Len() < len(raw) {
		return buf.Bytes(), buf, true
	}
	putSyncerBodyBuf(buf)
	return raw, nil, false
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
func doJSONRequestWithOptions(ctx context.Context, cli *http.Client, method, targetURL, token string, body any, out any, compressBody bool, onResp func(*http.Response)) error {
	var bodyReader io.Reader
	var encBuf *bytes.Buffer
	var gzBuf *bytes.Buffer
	var gzipped bool
	if body != nil {
		var raw []byte
		if rm, ok := body.(json.RawMessage); ok {
			raw = []byte(rm)
		} else {
			encBuf = syncerBodyBufPool.Get().(*bytes.Buffer)
			encBuf.Reset()
			enc := json.NewEncoder(encBuf)
			enc.SetEscapeHTML(true)
			if err := enc.Encode(body); err != nil {
				putSyncerBodyBuf(encBuf)
				return err
			}
			raw = encBuf.Bytes()
			if len(raw) > 0 && raw[len(raw)-1] == '\n' {
				raw = raw[:len(raw)-1]
			}
		}
		if compressBody {
			raw, gzBuf, gzipped = maybeGzipBytesPooled(raw)
		}
		bodyReader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, targetURL, bodyReader)
	if err != nil {
		putSyncerBodyBuf(gzBuf)
		putSyncerBodyBuf(encBuf)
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
	putSyncerBodyBuf(gzBuf)
	putSyncerBodyBuf(encBuf)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if onResp != nil {
		onResp(resp)
	}
	raw, pb, tooLarge, err := readBoundedBodyPooled(resp.Body, resp.ContentLength, maxJSONResponseBytes)
	defer putSyncerBodyBuf(pb)
	if err != nil {
		return err
	}
	if tooLarge {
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
	data, tooLarge, err := readBoundedBody(resp.Body, resp.ContentLength, MaxSyncFileSize)
	if err != nil {
		return nil, err
	}
	if tooLarge {
		return nil, fmt.Errorf("file %q exceeds max sync size (%d bytes)", relPath, MaxSyncFileSize)
	}
	return data, nil
}
func pushPeerFileWithGzip(ctx context.Context, cli *http.Client, base, token, hostID string, entry FileEntry, data []byte, allowGzip bool) (string, error) {
	var ub strings.Builder
	ub.Grow(len(base) + 64 + len(entry.Path) + len(hostID) + len(entry.SHA256) + len(entry.VC)*24)
	ub.WriteString(base)
	ub.WriteString("/api/sync/file?host=")
	ub.WriteString(url.QueryEscape(hostID))
	ub.WriteString("&mtime=")
	var numBuf [24]byte
	ub.Write(strconv.AppendInt(numBuf[:0], entry.ModTimeUnix, 10))
	ub.WriteString("&path=")
	ub.WriteString(url.QueryEscape(entry.Path))
	if entry.Deleted {
		ub.WriteString("&deleted=1")
	}
	if entry.SHA256 != "" {
		ub.WriteString("&sha256=")
		ub.WriteString(url.QueryEscape(entry.SHA256))
	}
	if len(entry.VC) > 0 {
		ub.WriteString("&vc=")
		ub.WriteString(url.QueryEscape(entry.VC.MarshalJSONString()))
	}
	u := ub.String()
	payload := data
	var gzBuf *bytes.Buffer
	var gzipped bool
	if allowGzip && !entry.Deleted && !isSyncerPrecompressedPath(entry.Path) {
		payload, gzBuf, gzipped = maybeGzipBytesPooled(data)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, u, bytes.NewReader(payload))
	if err != nil {
		putSyncerBodyBuf(gzBuf)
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
	putSyncerBodyBuf(gzBuf)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	pb := syncerBodyBufPool.Get().(*bytes.Buffer)
	pb.Reset()
	_, _ = pb.ReadFrom(io.LimitReader(resp.Body, 1<<16))
	raw := pb.Bytes()
	defer putSyncerBodyBuf(pb)
	if resp.StatusCode >= 400 {
		bodyStr := strings.TrimSpace(string(raw))
		skipHdr := strings.TrimSpace(resp.Header.Get("X-Pebble-Sync-Skip"))
		if resp.StatusCode == http.StatusRequestEntityTooLarge ||
			strings.EqualFold(skipHdr, "local_oversized") ||
			strings.EqualFold(skipHdr, "managed_path") ||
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
